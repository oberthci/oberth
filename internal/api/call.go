package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Server) callTool(w http.ResponseWriter, r *http.Request, c apicontract.Caller, x rpcExchange) {
	req, resp := x.req, x.resp
	params, err := readCallParams(req.Params)
	if err != nil {
		resp.Error = &rpcError{-32602, refusal("input").Reason(), s.publicError(r.Context(), err)}
		s.writeRPC(w, r, resp)
		return
	}
	lookupCtx := callContext(r.Context(), c, params)
	t, ok := s.config.Registry.entries[params.Name]
	if !ok {
		resp.Error = &rpcError{-32602, refusal("unknown").Reason(), nil}
		s.writeRPC(w, r, resp)
		return
	}
	if observationTool(req, params.Name) {
		s.createTask(w, r.WithContext(lookupCtx), c, observationCall{x, params, t})
		return
	}
	if params.Name == "run_next" {
		s.runDecision(w, r.WithContext(lookupCtx), c, decisionCall{x, params})
		return
	}
	trace := s.toolTrace(t.meta, r.Header)
	defer s.finishTrace(trace)
	release, err := s.reserveCall(c, t.meta)
	if err != nil {
		resp.Result = s.toolFailure(lookupCtx, err, trace)
		s.writeRPC(w, r, resp)
		return
	}
	defer release()
	budget := s.rpcBudget(w, r, x.resp)
	ctx := context.WithValue(lookupCtx, budgetKey{}, budget)
	if !t.meta.Mutation {
		var cancel context.CancelFunc
		ctx, cancel = s.observationContext(ctx)
		defer cancel()
	}
	p, err := s.config.Registry.prepare(ctx, c, params.Name, params.Arguments)
	if budget.expired {
		return
	}
	if err != nil {
		resp.Result = s.toolFailure(lookupCtx, err, trace)
		s.writeRPC(w, r, resp)
		return
	}
	if !p.meta.LongPoll {
		value, err := p.call(ctx)
		err = s.auditAgentRead(ctx, c, value, err)
		if budget.expired {
			return
		}
		resp.Result = s.toolResponse(lookupCtx, toolReply{value, err, p.meta}, trace)
		s.writeRPC(w, r, resp)
		return
	}
	s.longPoll(ctx, w, r, streamInvocation{c, p, resp, trace})
}

func readCallParams(raw json.RawMessage) (callParams, error) {
	var params callParams
	err := decode(raw, &params, apicontract.RequestBytes)
	if string(params.Arguments) == "null" {
		params.Arguments = nil
	}
	return params, err
}

func callContext(ctx context.Context, c apicontract.Caller, params callParams) context.Context {
	ctx = context.WithValue(ctx, nextFormKey{}, c)
	return stateport.WithHoldParticipant(withLookupTool(ctx, params.Name), model.HoldParticipant{Actor: c.Actor.Identity, Label: c.Agent, Host: c.Host, Session: c.LeaseSession})
}

func (s *Server) longPoll(ctx context.Context, w http.ResponseWriter, r *http.Request, v streamInvocation) {
	p, resp := v.prepared, v.response
	if acceptsSSE(r.Header) {
		s.streamCall(ctx, w, r, v)
		return
	}

	value, err := p.call(ctx)
	if budget := requestBudget(ctx); budget != nil && budget.expired {
		return
	}
	if s.draining.Load() {
		resp.Error = drainRPC()
	} else {
		resp.Result = s.toolResponse(ctx, toolReply{value, err, p.meta}, v.trace)
	}
	s.writeRPC(w, r, resp)
}

type toolReply struct {
	value any
	err   error
	meta  apicontract.Metadata
}

func (s *Server) toolResponse(ctx context.Context, reply toolReply, traces ...*Diagnostic) toolResult {
	traceOutcome(traces, Complete)
	if reply.err != nil {
		return s.toolFailure(ctx, reply.err, traces...)
	}
	if batch, ok := reply.value.(apicontract.IssueManyResult); ok {
		batch.Issues = slices.Clone(batch.Issues)
		for i := range batch.Issues {
			if batch.Issues[i].Error != nil {
				batch.Issues[i].Error = lookupDetail(ctx, batch.Issues[i].Error)
			}
		}
		reply.value = batch
	}
	data, err := encodeBounded(reply.value, reply.meta.OutputBytes)
	if err != nil {
		return s.toolFailure(ctx, err, traces...)
	}
	data, err = s.nextForm(ctx, data)
	if err != nil {
		return s.toolFailure(ctx, err, traces...)
	}
	if len(data) > reply.meta.OutputBytes {
		return s.toolFailure(ctx, refusal("output"), traces...)
	}
	blocks := []content{{"text", string(data)}}
	if timedOut(reply.value) {
		blocks = append(blocks, content{"text", reply.meta.TimeoutGuidance()})
	}
	result := toolResult{Content: blocks, StructuredContent: json.RawMessage(data)}
	if page, ok := reply.value.(apicontract.EventResult); ok {
		result.openHoldDeliveries = page.OpenHoldDeliveries
	}
	return result
}
func (s *Server) toolFailure(ctx context.Context, err error, traces ...*Diagnostic) toolResult {
	traceOutcome(traces, Failed)
	e := s.publicError(ctx, err, traces...)
	data, _ := json.Marshal(e)
	data, _ = s.nextForm(ctx, data)
	return toolResult{Content: []content{{"text", string(data)}}, IsError: true}
}
func drainRPC() *rpcError {
	return &rpcError{RestartingRPCCode, refusal("restarting").Reason(), refusal("restarting")}
}

func (s *Server) reserveCall(c apicontract.Caller, m apicontract.Metadata) (func(), error) {
	if !m.LongPoll {
		return func() {}, nil
	}
	return s.reserveStream("wait", c.Actor.Identity)
}

func timedOut(value any) bool {
	switch wait := value.(type) {
	case apicontract.WaitResult:
		return wait.TimedOut
	case apicontract.PromotionWaitResult:
		return wait.TimedOut
	case apicontract.EventResult:
		return wait.TimedOut
	}
	return false
}
