package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func observationTool(req apicontract.MCPRequest, name string) bool {
	return req.SupportsTasks() && (name == "run_wait" || name == "commit_wait" || name == "events_wait" || name == "promote_status")
}

func (s *Server) taskCapability(w http.ResponseWriter, r *http.Request, x rpcExchange) bool {
	if x.req.SupportsTasks() {
		return true
	}
	problem := refusal("taskCapability")
	x.resp.Error = &rpcError{-32021, problem.Reason(), map[string]any{"reason": problem.Reason(), "remedy": problem.Remedy(), "requiredCapabilities": map[string]any{"extensions": map[string]any{apicontract.TasksExtension: map[string]any{}}}}}
	s.writeRPC(w, r, x.resp)
	return false
}

type observationCall struct {
	Exchange rpcExchange
	Params   callParams
	Tool     Tool
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request, c apicontract.Caller, call observationCall) {
	x, p, t := call.Exchange, call.Params, call.Tool
	trace := s.toolTrace(t.meta, nil)
	defer s.finishTrace(trace)
	trace.Outcome = Complete
	if !visible(c, t.meta) || s.config.Observations == nil {
		problem := refusal("task")
		if !visible(c, t.meta) {
			problem = refusal("forbidden")
		}
		x.resp.Error = &rpcError{-32602, problem.Reason(), problem}
		s.writeRPC(w, r, x.resp)
		return
	}
	raw, err := observationArguments(p, t.meta.InputBytes)
	budget := s.rpcBudget(w, r, x.resp)
	if err == nil {
		ctx, cancel := s.taskRequestContext(r.Context())
		defer cancel()
		task, createErr := deliverTask(ctx, budget, func(ctx context.Context) (apicontract.Task, error) {
			task, err := s.config.Observations.CreateTask(ctx, c, p.Name, raw)
			return s.nextTask(ctx, task, err)
		})
		err = createErr
		if err == nil {
			x.resp.Result = struct {
				apicontract.Task
				ResultType string `json:"resultType"`
			}{task, "task"}
		}
	}
	if budget.expired {
		return
	}
	if err != nil {
		if s.draining.Load() {
			x.resp.Error = drainRPC()
		} else {
			x.resp.Result = s.toolFailure(r.Context(), err, trace)
		}
	}
	s.writeRPC(w, r, x.resp)
}

func observationArguments(p callParams, limit int) (json.RawMessage, error) {
	var input any
	switch p.Name {
	case "run_wait":
		input = &apicontract.RunWaitArgs{}
	case "commit_wait":
		input = &apicontract.WaitArgs{}
	case "events_wait":
		input = &apicontract.EventsWaitArgs{}
	case "promote_status":
		input = &apicontract.PromoteStatusArgs{}
	}
	if err := decode(p.Arguments, input, limit); err != nil {
		return nil, err
	}
	if err := validateInput(input); err != nil {
		return nil, err
	}
	if q, ok := input.(*apicontract.EventsWaitArgs); ok && q.TimeoutS == 0 {
		q.TimeoutS = 86400
	}
	apicontract.ApplyDefaults(reflect.ValueOf(input).Elem())
	return json.Marshal(input)
}

func (s *Server) taskRPC(w http.ResponseWriter, r *http.Request, c apicontract.Caller, x rpcExchange) {
	if !s.taskCapability(w, r, x) {
		return
	}
	var p struct {
		apicontract.MCPParams
		TaskID string `json:"taskId"`
	}
	err := decode(x.req.Params, &p, apicontract.RequestBytes)
	budget := s.rpcBudget(w, r, x.resp)
	budget.protocolError = true
	if err == nil && (p.TaskID == "" || len(p.TaskID) > 128 || s.config.Observations == nil) {
		err = refusal("task")
	}
	if err == nil {
		ctx, cancel := s.taskReadContext(r.Context(), x.req.Method)
		defer cancel()
		task, readErr := deliverTask(ctx, budget, func(ctx context.Context) (apicontract.Task, error) {
			task, err := s.readTask(ctx, c, p.TaskID, x.req.Method)
			return s.nextTask(ctx, task, err)
		})
		err = readErr
		if err == nil {
			if x.req.Method == "tasks/get" {
				x.resp.Result = task
			} else {
				x.resp.Result = map[string]any{}
			}
		}
	}
	if budget.expired {
		return
	}
	if err != nil {
		if s.draining.Load() {
			x.resp.Error = drainRPC()
		} else {
			x.resp.Error = &rpcError{-32602, refusal("task").Reason(), s.publicError(r.Context(), err)}
		}
	}
	s.writeRPC(w, r, x.resp)
}

func deliverTask(ctx context.Context, budget *deliveryBudget, call func(context.Context) (apicontract.Task, error)) (apicontract.Task, error) {
	deadline, _ := ctx.Deadline()
	_ = http.NewResponseController(budget.writer).SetWriteDeadline(deadline)
	// The timeout reply shares the request's delivery budget with its work.
	ctx, cancel := context.WithDeadline(ctx, deadline.Add(-100*time.Millisecond))
	defer cancel()
	return ownedCall(ctx, func() (apicontract.Task, error) { return call(ctx) }, func() {
		budget.expire(ctx, apicontract.Metadata{OutputBytes: apicontract.ResponseBytes}, nil)
	})
}

// These timers bound HTTP reads, independently of the durable observation deadline.
func (s *Server) taskRequestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	observing, stop := s.observationContext(ctx)
	bounded, cancel := context.WithTimeout(observing, 10*time.Second)
	return bounded, func() { cancel(); stop() }
}

func (s *Server) readTask(ctx context.Context, c apicontract.Caller, id, method string) (apicontract.Task, error) {
	if method != "tasks/get" {
		return s.config.Observations.ReadTask(ctx, c, id, method == "tasks/cancel")
	}
	release, err := s.reserveCall(c, apicontract.Metadata{LongPoll: true})
	if err != nil {
		return apicontract.Task{}, err
	}
	defer release()
	return s.config.Observations.WaitTask(ctx, c, id)
}
