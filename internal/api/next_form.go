package api

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type nextFormKey struct{}

func (s *Server) nextError(ctx context.Context, problem *rpcError) *rpcError {
	if problem == nil || problem.Data == nil {
		return problem
	}
	data, err := json.Marshal(problem.Data)
	if err != nil {
		return problem
	}
	data, err = s.nextForm(ctx, data)
	if err != nil {
		return problem
	}
	return &rpcError{problem.Code, problem.Message, json.RawMessage(data)}
}

// Guidance uses the same visibility predicate as tools/list and dispatch.
// A hidden action becomes a read; advice never grants the missing authority.
func (s *Server) nextForm(ctx context.Context, data []byte) ([]byte, error) {
	caller, ok := ctx.Value(nextFormKey{}).(apicontract.Caller)
	if !ok {
		return data, nil
	}
	return s.projectNext(data, caller)
}

func (s *Server) projectNext(data json.RawMessage, caller apicontract.Caller) (json.RawMessage, error) {
	if len(data) == 0 {
		return data, nil
	}
	if data[0] == '[' {
		return s.projectNextArray(data, caller)
	}
	if data[0] != '{' {
		return data, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	for key, child := range object {
		if key == "data" {
			continue
		} // Durable event data is opaque, not server advice.
		switch key {
		case "next", "first_command", "next_command", "remedy":
			if !nextCallObject(child) {
				continue
			}
			next, err := s.nextField(caller, object[key], key)
			if err != nil {
				return nil, err
			}
			setNextField(object, key, next)
		default:
			projected, err := s.projectNext(child, caller)
			if err != nil {
				return nil, err
			}
			object[key] = projected
		}
	}
	return apicontract.RewriteObject(data, object)
}

// Authored maps may use advice keys; only call objects are advice.
func nextCallObject(data json.RawMessage) bool {
	var call map[string]json.RawMessage
	return json.Unmarshal(data, &call) == nil && call["name"] != nil && call["arguments"] != nil
}

func setNextField(object map[string]json.RawMessage, key string, next *stepmodel.NextStep) {
	if next != nil {
		object[key], _ = json.Marshal(next)
		return
	}
	if key == "remedy" {
		preserveRemedy(object, object[key])
		return
	}
	delete(object, key)
}

func preserveRemedy(object map[string]json.RawMessage, data json.RawMessage) {
	var message string
	if json.Unmarshal(data, &message) != nil {
		var next stepmodel.NextStep
		if json.Unmarshal(data, &next) != nil {
			return
		}
		message = next.Message
	}
	if message == "" {
		delete(object, "remedy")
		return
	}
	object["remedy"], _ = json.Marshal(message)
}

func (s *Server) nextField(caller apicontract.Caller, data json.RawMessage, key string) (*stepmodel.NextStep, error) {
	if key == "remedy" && len(data) > 0 && data[0] == '"' {
		return nil, nil
	}
	var next *stepmodel.NextStep
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&next); err != nil {
		return nil, err
	}
	if next == nil || s.executableNext(caller, next) {
		return next, nil
	}
	if key == "remedy" {
		return nil, nil
	}
	return s.fallbackNext(caller, "Ask an operator for this action."), nil
}

func (s *Server) projectNextArray(data json.RawMessage, caller apicontract.Caller) (json.RawMessage, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	for i := range list {
		projected, err := s.projectNext(list[i], caller)
		if err != nil {
			return nil, err
		}
		list[i] = projected
	}
	return json.Marshal(list)
}

func (s *Server) fallbackNext(c apicontract.Caller, message string) *stepmodel.NextStep {
	next := stepmodel.NextCall("run_list", map[string]any{})
	if !s.executableNext(c, next) {
		return nil
	}
	next.Message = message
	return next
}

func (s *Server) nextTask(ctx context.Context, task apicontract.Task, err error) (apicontract.Task, error) {
	if err != nil {
		return task, err
	}
	if len(task.Result) > 0 {
		task.Result, err = s.nextTaskResult(ctx, task.Result)
		if err != nil {
			return task, err
		}
	}
	if len(task.Error) > 0 {
		var problem rpcError
		if err := json.Unmarshal(task.Error, &problem); err != nil {
			return task, err
		}
		task.Error, err = json.Marshal(s.nextError(ctx, &problem))
	}
	return task, err
}

func (s *Server) nextTaskResult(ctx context.Context, data json.RawMessage) (json.RawMessage, error) {
	var result struct {
		toolResult
		ResultType string `json:"resultType"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if len(result.Content) == 0 {
		return data, nil
	}
	body, err := s.nextForm(ctx, []byte(result.Content[0].Text))
	if err != nil {
		return nil, err
	}
	result.Content[0].Text = string(body)
	if result.StructuredContent != nil {
		result.StructuredContent = json.RawMessage(body)
	}
	return json.Marshal(result)
}
