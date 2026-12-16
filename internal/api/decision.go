package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type decisionEntry struct {
	Owner     string
	Arguments [32]byte
	Target    apicontract.RunDecision
	Expires   time.Time
	Result    *apicontract.RunDecision
}
type decisionForms struct {
	mu      sync.Mutex
	entries map[string]decisionEntry
}

func formCapability(req rpcRequest) bool {
	var caps struct {
		Elicitation map[string]json.RawMessage `json:"elicitation"`
	}
	if json.Unmarshal(req.Metadata().Meta[apicontract.ClientCapabilitiesMeta], &caps) != nil {
		return false
	}
	var form map[string]json.RawMessage
	return json.Unmarshal(caps.Elicitation["form"], &form) == nil && form != nil
}

type decisionCall struct {
	Exchange rpcExchange
	Params   callParams
}

func (s *Server) runDecision(w http.ResponseWriter, r *http.Request, c apicontract.Caller, call decisionCall) {
	x, p := call.Exchange, call.Params
	if !formCapability(x.req) {
		problem := refusal("formCapability")
		x.resp.Error = &rpcError{-32021, problem.Reason(), map[string]any{"reason": problem.Reason(), "remedy": problem.Remedy(), "requiredCapabilities": map[string]any{"elicitation": map[string]any{"form": map[string]any{}}}}}
		s.writeRPC(w, r, x.resp)
		return
	}
	budget := s.rpcBudget(w, r, x.resp)
	ctx, cancel := s.observationContext(context.WithValue(r.Context(), budgetKey{}, budget))
	defer cancel()
	target, err := s.decisionTarget(ctx, c, p)
	if budget.expired {
		return
	}
	if err != nil {
		x.resp.Result = s.toolFailure(r.Context(), err)
		s.writeRPC(w, r, x.resp)
		return
	}
	var args apicontract.RunNextArgs
	if err := json.Unmarshal(p.Arguments, &args); err != nil {
		x.resp.Result = s.toolFailure(r.Context(), err)
		s.writeRPC(w, r, x.resp)
		return
	}
	canonical, _ := json.Marshal(args)
	result, err := s.decide(c, p, target, sha256.Sum256(canonical))
	if err != nil {
		x.resp.Result = s.toolFailure(r.Context(), err)
	} else {
		x.resp.Result = result
	}
	s.writeRPC(w, r, x.resp)
}

func (s *Server) decisionTarget(ctx context.Context, c apicontract.Caller, p callParams) (apicontract.RunDecision, error) {
	prepared, err := s.config.Registry.prepare(ctx, c, p.Name, p.Arguments)
	if err != nil {
		return apicontract.RunDecision{}, err
	}
	value, err := prepared.call(ctx)
	if err != nil {
		return apicontract.RunDecision{}, err
	}
	target, ok := value.(apicontract.RunDecision)
	if !ok || !target.ValidTarget() {
		return target, refusal("decision")
	}
	return target, nil
}

func (s *Server) decide(c apicontract.Caller, p callParams, target apicontract.RunDecision, digest [32]byte) (any, error) {
	s.forms.mu.Lock()
	defer s.forms.mu.Unlock()
	if s.forms.entries == nil {
		s.forms.entries = map[string]decisionEntry{}
	}
	if p.RequestState == "" {
		return s.newDecision(c, p, target, digest)
	}
	entry, ok := s.forms.entries[p.RequestState]
	if !ok || entry.Owner != c.Actor.Identity || entry.Arguments != digest || entry.Target != target {
		return nil, refusal("decision")
	}
	if !s.config.Runtime.Now().Before(entry.Expires) {
		delete(s.forms.entries, p.RequestState)
		return nil, refusal("decision")
	}
	if entry.Result != nil {
		return decisionToolResult(*entry.Result), nil
	}
	if len(p.InputResponses) == 0 {
		return decisionInput(p.RequestState, target), nil
	}
	decision, err := answeredDecision(target, p.InputResponses)
	if err != nil {
		return nil, err
	}
	entry.Result = &decision
	s.forms.entries[p.RequestState] = entry
	return decisionToolResult(decision), nil
}

// The form lock serializes expiry, allocation and consumption.
func (s *Server) newDecision(c apicontract.Caller, p callParams, target apicontract.RunDecision, digest [32]byte) (any, error) {
	if len(p.InputResponses) != 0 {
		return nil, refusal("decision")
	}
	now, count := s.config.Runtime.Now(), 0
	for id, entry := range s.forms.entries {
		if !now.Before(entry.Expires) {
			delete(s.forms.entries, id)
		} else if entry.Owner == c.Actor.Identity {
			count++
		}
	}
	if count >= 64 {
		return nil, refusal("decisionQuota")
	}
	id := s.config.Runtime.Nonce()
	if id == "" {
		return nil, refusal("decision")
	}
	if _, exists := s.forms.entries[id]; exists {
		return nil, refusal("decision")
	}
	s.forms.entries[id] = decisionEntry{Owner: c.Actor.Identity, Arguments: digest, Target: target, Expires: now.Add(15 * time.Minute)}
	return decisionInput(id, target), nil
}

func answeredDecision(target apicontract.RunDecision, responses map[string]json.RawMessage) (apicontract.RunDecision, error) {
	if len(responses) != 1 {
		return target, refusal("decision")
	}
	var answer struct {
		Action  string                     `json:"action"`
		Content map[string]json.RawMessage `json:"content,omitempty"`
	}
	if err := decode(responses["fresh_run"], &answer, 4096); err != nil || len(answer.Content) != 0 {
		return target, refusal("decision")
	}
	switch answer.Action {
	case "accept":
		target.Decision = "fresh_run"
		target.NextCommand = stepmodel.NextCall("run_rerun", map[string]any{"id": target.RunID})
	case "decline":
		target.Decision = "declined"
	case "cancel":
		target.Decision = "cancelled"
	default:
		return target, refusal("decision")
	}
	return target, nil
}

func decisionInput(id string, target apicontract.RunDecision) any {
	return map[string]any{"resultType": "input_required", "requestState": id, "_meta": map[string]any{"io.oberth/runDecision": target}, "inputRequests": map[string]any{"fresh_run": map[string]any{"method": "elicitation/create", "params": map[string]any{"mode": "form", "message": fmt.Sprintf("Request a fresh full unassisted run after resumed run %q passed at fix %q? Answering creates no run.", target.RunID, target.FixSHA), "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}}}}}
}

func decisionToolResult(decision apicontract.RunDecision) toolResult {
	data, _ := json.Marshal(decision)
	return toolResult{Content: []content{{"text", string(data)}}, StructuredContent: json.RawMessage(data)}
}
