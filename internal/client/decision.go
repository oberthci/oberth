package client

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"time"
)

type decisionPrompt struct {
	State  string                     `json:"requestState"`
	Meta   map[string]json.RawMessage `json:"_meta"`
	Inputs map[string]struct {
		Method string `json:"method"`
		Params struct {
			Mode string `json:"mode"`
		} `json:"params"`
	} `json:"inputRequests"`
}
type decisionContinuation struct {
	Definition  apicontract.Definition
	Input       json.RawMessage
	Wire        rpcExchange
	Prompt      decisionPrompt
	Target      apicontract.RunDecision
	Action      string
	AnswerError error
}

func formMetadata() map[string]json.RawMessage {
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"elicitation":{"form":{}}}`)
	return meta
}

// CallDecision supports only read-only run-next forms; answering never dispatches CI.
func (c *Client) CallDecision(ctx context.Context, d apicontract.Definition, input json.RawMessage, answer func(context.Context, apicontract.RunDecision) (string, error)) (json.RawMessage, bool, error) {
	if d.Name != "run_next" || answer == nil {
		return nil, false, failure("interaction", nil)
	}
	params, _ := json.Marshal(map[string]any{"_meta": formMetadata()})
	wire := rpcExchange{request: rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}}
	data, refused, _, err := c.call(ctx, d, input, wire)
	if err != nil || refused {
		return data, refused, err
	}
	if kind, err := apicontract.ResultTypeForID(data, wire.request.ID); err != nil {
		return nil, false, failure("reply", err)
	} else if kind == "complete" {
		payload, refused, _, err := apicontract.ToolPayload(data)
		return payload, refused, err
	}
	prompt, target, err := decodeDecisionPrompt(data)
	if err != nil {
		return nil, false, err
	}
	action, answerErr := answer(ctx, target)
	if answerErr != nil {
		action = "cancel"
	}
	switch action {
	case "accept", "decline", "cancel":
	default:
		action = "cancel"
	}
	return c.completeDecision(ctx, decisionContinuation{d, input, wire, prompt, target, action, answerErr})
}

func decodeDecisionPrompt(data json.RawMessage) (decisionPrompt, apicontract.RunDecision, error) {
	var request struct {
		Result decisionPrompt `json:"result"`
	}
	var target apicontract.RunDecision
	if kind, _ := apicontract.ResultTypeForID(data, json.RawMessage("1")); kind != "input_required" {
		return request.Result, target, failure("interaction", nil)
	}
	if json.Unmarshal(data, &request) != nil {
		return request.Result, target, failure("reply", nil)
	}
	prompt := request.Result
	if prompt.State == "" || len(prompt.Inputs) != 1 || prompt.Inputs["fresh_run"].Method != "elicitation/create" || prompt.Inputs["fresh_run"].Params.Mode != "form" {
		return prompt, target, failure("interaction", nil)
	}
	if json.Unmarshal(prompt.Meta["io.oberth/runDecision"], &target) != nil || !target.ValidTarget() {
		return prompt, target, failure("reply", nil)
	}
	return prompt, target, nil
}

func (c *Client) completeDecision(ctx context.Context, next decisionContinuation) (json.RawMessage, bool, error) {
	params, _ := json.Marshal(map[string]any{"_meta": formMetadata(), "requestState": next.Prompt.State, "inputResponses": map[string]any{"fresh_run": map[string]string{"action": next.Action}}})
	next.Wire.request.Params = params
	replyCtx := ctx
	if next.AnswerError != nil || ctx.Err() != nil {
		var cancel context.CancelFunc
		replyCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
	}
	data, refused, _, err := c.call(replyCtx, next.Definition, next.Input, next.Wire)
	if next.AnswerError != nil {
		return nil, false, next.AnswerError
	}
	if err != nil || refused {
		return data, refused, err
	}
	if kind, err := apicontract.ResultTypeForID(data, json.RawMessage("1")); err != nil || kind != "complete" {
		return nil, false, failure("interaction", err)
	}
	payload, refused, _, err := apicontract.ToolPayload(data)
	if err == nil && !refused {
		err = validateDecision(payload, next)
	}
	return payload, refused, err
}

func validateDecision(payload json.RawMessage, next decisionContinuation) error {
	var decision apicontract.RunDecision
	if json.Unmarshal(payload, &decision) != nil {
		return failure("reply", nil)
	}
	target := decision
	target.Decision, target.NextCommand = "", nil
	if !reflect.DeepEqual(target, next.Target) {
		return failure("reply", nil)
	}
	switch decision.Decision {
	case "fresh_run":
		if next.Action != "accept" || !reflect.DeepEqual(decision.NextCommand, stepmodel.NextCall("run_rerun", map[string]any{"id": target.RunID})) {
			return failure("reply", nil)
		}
	case "declined", "cancelled":
		if decision.NextCommand != nil {
			return failure("reply", nil)
		}
	default:
		return failure("reply", nil)
	}
	return nil
}
