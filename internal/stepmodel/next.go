package stepmodel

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
