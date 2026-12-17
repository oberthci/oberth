package api

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sync"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Advice is checked without preparing or executing a handler. The schema is
// exactly the declaration advertised by tools/list; typed bounds also apply.
func (s *Server) executableNext(c apicontract.Caller, next *stepmodel.NextStep) bool {
	tool, ok := s.config.Registry.entries[next.Name]
	if !ok || !visible(c, tool.meta) || next.Arguments == nil {
		return false
	}
	raw, err := json.Marshal(next.Arguments)
	if err != nil {
		return false
	}
	input := reflect.New(tool.inputType).Interface()
	if decode(raw, input, tool.meta.InputBytes) != nil || validateInput(input) != nil {
		return false
	}
	schema := nextInputSchema(tool.inputType)
	return schema != nil && schema.Validate(next.Arguments) == nil
}

//nolint:gochecknoglobals // Immutable compiled declarations, shared across registries.
var nextInputSchemas sync.Map

func nextInputSchema(t reflect.Type) *jsonschema.Schema {
	if build, ok := nextInputSchemas.Load(t); ok {
		return build.(func() *jsonschema.Schema)()
	}
	build, _ := nextInputSchemas.LoadOrStore(t, sync.OnceValue(func() *jsonschema.Schema {
		raw, err := json.Marshal(schemaFor(t))
		if err != nil {
			return nil
		}
		document, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		compiler := jsonschema.NewCompiler()
		const location = "urn:oberth:next-input"
		if compiler.AddResource(location, document) != nil {
			return nil
		}
		schema, err := compiler.Compile(location)
		if err != nil {
			return nil
		}
		return schema
	}))
	return build.(func() *jsonschema.Schema)()
}
