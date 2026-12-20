package stepmodel

import "encoding/json"

const BeforeResumeFinishing = "resume_finishing"

// NextStep is advice, never authority to execute. Before describes local work
// in a CLI flow; Message carries context rather than a second command form.
type NextStep struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
	Before    string         `json:"before,omitempty"`
	Message   string         `json:"message,omitempty"`
}

func NextCall(name string, arguments map[string]any) *NextStep {
	return &NextStep{Name: name, Arguments: arguments}
}

// TaskWait is a Task's own next wait: commit_wait keeps its tool, run_wait keeps
// its until, and only a held wait continues by after_task.
func TaskWait(tool, id, until, taskID string) *NextStep {
	if tool == "commit_wait" {
		return NextCall(tool, map[string]any{"id": id})
	}
	args := map[string]any{"id": id}
	if until != "" {
		args["until"] = until
	}
	if until == "held" {
		args["after_task"] = taskID
	}
	return NextCall("run_wait", args)
}

// CallText names the tool and its JSON arguments, as agents send them.
func (n *NextStep) CallText() string {
	args, _ := json.Marshal(n.Arguments)
	return n.Name + " " + string(args)
}

// Clone owns the call's JSON arguments independently of its source projection.
func (n *NextStep) Clone() *NextStep {
	if n == nil {
		return nil
	}
	next := *n
	if n.Arguments != nil {
		next.Arguments = cloneNextValue(n.Arguments).(map[string]any)
	}
	return &next
}

func cloneNextValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, child := range v {
			out[key] = cloneNextValue(child)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = cloneNextValue(child)
		}
		return out
	default:
		return value
	}
}

// IsNextCall recognizes advice fields; each consumer still validates its own
// executable calls and renders them in its own scope. Null fields are recognized
// so malformed producer advice reaches validation instead of passing as data.
func IsNextCall(data json.RawMessage) bool {
	var call map[string]json.RawMessage
	return json.Unmarshal(data, &call) == nil && call["name"] != nil && call["arguments"] != nil
}
