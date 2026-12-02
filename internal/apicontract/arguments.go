package apicontract

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Argument describes one declared field. Position zero means flags only;
// Positional means the command line takes it only by its position.
type Argument struct {
	Name                            string
	Field                           reflect.StructField
	Required, Sensitive, Positional bool
	Position                        int
}

type argumentDeclaration struct {
	argument    Argument
	defaultText string
	defaultInt  int64
	timeout     bool
}

type argumentMetadata struct {
	fields  []argumentDeclaration
	timeout int
}

//nolint:gochecknoglobals // Immutable metadata for compiled declaration types; no request values.
var argumentTypes sync.Map

func declaredArguments(t reflect.Type) *argumentMetadata {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if value, ok := argumentTypes.Load(t); ok {
		return value.(func() *argumentMetadata)()
	}
	value, _ := argumentTypes.LoadOrStore(t, sync.OnceValue(func() *argumentMetadata {
		metadata := &argumentMetadata{fields: buildArguments(t), timeout: -1}
		for i, field := range metadata.fields {
			if field.timeout {
				metadata.timeout = i
				break
			}
		}
		return metadata
	}))
	return value.(func() *argumentMetadata)()
}

func buildArguments(t reflect.Type) []argumentDeclaration {
	if t.Kind() != reflect.Struct {
		return nil
	}
	var fields []argumentDeclaration
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			for _, child := range declaredArguments(f.Type).fields {
				child.argument.Field.Index = append([]int{i}, child.argument.Field.Index...)
				fields = append(fields, child)
			}
			continue
		}
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		position, _ := strconv.Atoi(f.Tag.Get("position"))
		text := f.Tag.Get("default")
		number, _ := strconv.ParseInt(text, 10, 64)
		fields = append(fields, argumentDeclaration{
			argument:    Argument{Name: name, Field: f, Required: f.Tag.Get("required") == "true", Sensitive: f.Tag.Get("sensitive") == "true", Positional: position > 0 && f.Tag.Get("flag") == "-", Position: position},
			defaultText: text, defaultInt: number, timeout: f.Tag.Get("timeout") == "true",
		})
	}
	return fields
}

// Arguments flattens embedded declarations without assigning implicit positions.
// Returned indexes belong to the caller, independent of the cached declaration.
func Arguments(t reflect.Type) []Argument {
	fields := declaredArguments(t).fields
	if fields == nil {
		return nil
	}
	result := make([]Argument, len(fields))
	for i, field := range fields {
		result[i] = cloneArgument(field.argument)
	}
	return result
}

func cloneArgument(argument Argument) Argument {
	argument.Field.Index = slices.Clone(argument.Field.Index)
	return argument
}

// TimeoutField is the single interpretation of a declaration's timeout tag.
func TimeoutField(t reflect.Type) (Argument, bool) {
	metadata := declaredArguments(t)
	if metadata.timeout < 0 {
		return Argument{}, false
	}
	return cloneArgument(metadata.fields[metadata.timeout].argument), true
}

// TimeoutSeconds reads the requested timeout or its declared default.
func TimeoutSeconds(d Definition, input json.RawMessage) (string, int) {
	metadata := declaredArguments(d.InputType)
	if metadata.timeout < 0 {
		return "", 0
	}
	f := metadata.fields[metadata.timeout]
	var args map[string]json.RawMessage
	_ = json.Unmarshal(input, &args)
	var seconds int
	_ = json.Unmarshal(args[f.argument.Name], &seconds)
	if seconds == 0 {
		seconds = int(f.defaultInt)
	}
	return f.argument.Name, seconds
}

// ApplyDefaults assigns only declared zero-value defaults to a decoded input.
func ApplyDefaults(v reflect.Value) {
	for _, f := range declaredArguments(v.Type()).fields {
		value := v.FieldByIndex(f.argument.Field.Index)
		text := f.defaultText
		if text == "" || !value.IsZero() {
			continue
		}
		switch value.Kind() {
		case reflect.String:
			value.SetString(text)
		case reflect.Int, reflect.Int64:
			value.SetInt(f.defaultInt)
		}
	}
}

// InputTimeout clamps the declared timeout and updates the decoded input.
func InputTimeout(v reflect.Value, maximum time.Duration) time.Duration {
	metadata := declaredArguments(v.Type())
	if metadata.timeout < 0 {
		return 0
	}
	value := v.FieldByIndex(metadata.fields[metadata.timeout].argument.Field.Index)
	duration := min(time.Duration(value.Int())*time.Second, maximum)
	value.SetInt(int64(duration / time.Second))
	return duration
}
