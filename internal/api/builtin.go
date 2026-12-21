package api

import "github.com/oberthci/oberth/internal/apicontract"

// Builtin binds the pure declaration table to its typed service handlers.
func Builtin(b apicontract.Bindings) (*Registry, error) {
	r, err := NewRegistry(builtinTools(b))
	if err != nil {
		return nil, err
	}
	r.events = b.EventsWait.Handler
	return r, nil
}

func builtinTools(b apicontract.Bindings) []Tool {
	if !nilHandler(b.RunList.Handler) {
		b.RunList.Handler = runListInput{b.RunList.Handler}
	}
	entries := []Tool{}
	for _, d := range apicontract.Definitions(b) {
		entries = append(entries, bindDefinition(d))
	}
	return entries
}
