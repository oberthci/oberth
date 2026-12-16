package api

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type nextFormKey struct{}
type nextFormScope struct {
	caller    apicontract.Caller
	name      string
	arguments map[string]any
}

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
	scope, ok := ctx.Value(nextFormKey{}).(nextFormScope)
	if !ok {
		return data, nil
	}
	return s.projectNext(data, scope)
}

func (s *Server) projectNext(data json.RawMessage, scope nextFormScope) (json.RawMessage, error) {
	if len(data) == 0 {
		return data, nil
	}
	if data[0] == '[' {
		return s.projectNextArray(data, scope)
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
			next, err := s.nextField(scope, object, key)
			if err != nil {
				return nil, err
			}
			setNextField(object, key, next)
		default:
			projected, err := s.projectNext(child, scope)
			if err != nil {
				return nil, err
			}
			object[key] = projected
		}
	}
	return apicontract.RewriteObject(data, object)
}

func setNextField(object map[string]json.RawMessage, key string, next *stepmodel.NextStep) {
	if next != nil {
		object[key], _ = json.Marshal(next)
		return
	}
	if key == "remedy" {
		preserveRemedy(object, object[key])
	}
	delete(object, key)
}

func preserveRemedy(object map[string]json.RawMessage, data json.RawMessage) {
	var message string
	if json.Unmarshal(data, &message) != nil || message == "" {
		return
	}
	var context []string
	_ = json.Unmarshal(object["context"], &context)
	object["context"], _ = json.Marshal(append([]string{message}, context...))
}

func (s *Server) nextField(scope nextFormScope, object map[string]json.RawMessage, key string) (*stepmodel.NextStep, error) {
	if key == "remedy" {
		var message string
		if err := json.Unmarshal(object[key], &message); err != nil {
			return nil, err
		}
		if message == "" {
			return nil, nil
		}
		return s.remedyCall(scope, object, message), nil
	}
	var next *stepmodel.NextStep
	decoder := json.NewDecoder(bytes.NewReader(object[key]))
	decoder.UseNumber()
	if err := decoder.Decode(&next); err != nil {
		return nil, err
	}
	if next != nil && !s.listedNext(scope.caller, next.Name) {
		next = s.fallbackNext(scope.caller, "Ask an operator for this action.")
	}
	return next, nil
}

func (s *Server) projectNextArray(data json.RawMessage, scope nextFormScope) (json.RawMessage, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	for i := range list {
		projected, err := s.projectNext(list[i], scope)
		if err != nil {
			return nil, err
		}
		list[i] = projected
	}
	return json.Marshal(list)
}

func (s *Server) listedNext(c apicontract.Caller, name string) bool {
	tool, ok := s.config.Registry.entries[name]
	return ok && visible(c, tool.meta)
}

func (s *Server) remedyCall(scope nextFormScope, object map[string]json.RawMessage, message string) *stepmodel.NextStep {
	if string(object["code"]) == `"invariant"` {
		return s.fallbackNext(scope.caller, message)
	}
	name := s.remedyName(scope, object)
	if !s.listedNext(scope.caller, name) {
		return s.fallbackNext(scope.caller, message)
	}
	next := stepmodel.NextCall(name, s.remedyArguments(name, scope, object))
	next.Message = message
	schema := s.config.Registry.entries[name].meta.InputSchema
	if required, ok := schema["required"].([]string); ok {
		for _, key := range required {
			if _, known := next.Arguments[key]; !known {
				return s.fallbackNext(scope.caller, message)
			}
		}
	}
	return next
}

func (s *Server) remedyName(scope nextFormScope, object map[string]json.RawMessage) string {
	if string(object["code"]) == `"not_found"` {
		if strings.HasPrefix(scope.name, "issue_") {
			return "issue_list"
		}
		return "run_list"
	}
	if object["run_id"] != nil && object["hold_generation"] != nil {
		return "run_hold_list"
	}
	if strings.HasPrefix(scope.name, "run_hold_") || scope.name == "run_resume" {
		return "run_hold_list"
	}
	if source, ok := s.config.Registry.entries[scope.name]; ok {
		if source.meta.Mutation || source.meta.LongPoll {
			return source.meta.Check
		}
		return source.meta.Name
	}
	return "system_status"
}

func (s *Server) remedyArguments(name string, scope nextFormScope, object map[string]json.RawMessage) map[string]any {
	args := map[string]any{}
	schema := s.config.Registry.entries[name].meta.InputSchema
	properties, _ := schema["properties"].(apicontract.Schema)
	// Only selectors are carried forward; authored contents and credentials are not advice.
	for _, key := range []string{"id", "repo", "ref", "sha", "step"} {
		value, known := scope.arguments[key]
		if _, allowed := properties[key]; known && allowed {
			args[key] = value
		}
	}
	if id, ok := object["run_id"]; ok && name == "run_hold_list" {
		var value string
		if json.Unmarshal(id, &value) == nil {
			args["id"] = value
		}
	}
	return args
}

func (s *Server) fallbackNext(c apicontract.Caller, message string) *stepmodel.NextStep {
	if !s.listedNext(c, "run_list") {
		return nil
	}
	next := stepmodel.NextCall("run_list", map[string]any{})
	next.Message = message
	return next
}

func nextScope(c apicontract.Caller, name string, raw []byte) nextFormScope {
	scope := nextFormScope{caller: c, name: name}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	_ = decoder.Decode(&scope.arguments)
	return scope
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
