package api

import (
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/strictjson"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

func decode(raw []byte, dst any, limit int) error {
	if !utf8.Valid(raw) {
		return refusal("input")
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	return strictjson.DecodeStrictObject(raw, dst, limit)
}
func validateInput(input any) error { return requiredFields(reflect.ValueOf(input)) }

// Only wire shape, bounded sizes and explicitly tagged repository syntax belong here.
// Selector combinations, authored paths and audit target resolution belong to C2.
func requiredFields(v reflect.Value) error {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return requiredFields(v.Elem())
	case reflect.Slice:
		var errs []error
		for i := 0; i < v.Len(); i++ {
			if err := requiredFields(v.Index(i)); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	case reflect.Struct:
		// Check declared fields below.
	default:
		return nil
	}
	var errs []error
	for i, f := range inputFields(v.Type()) {
		value := v.Field(i)
		key := f.name
		if f.required && value.IsZero() {
			errs = append(errs, argumentError(key))
			continue
		}
		if err := fieldBounds(f, value); err != nil {
			errs = append(errs, argumentError(key))
		}
		if err := requiredFields(value); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
func fieldBounds(f inputField, v reflect.Value) error {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if (v.Kind() == reflect.Slice || v.Kind() == reflect.Map) && v.IsNil() && !f.required {
		return nil
	}
	if err := repositoryField(f.format, v); err != nil {
		return err
	}
	for _, bound := range f.bounds {
		if exceedsBound(f, v, bound) {
			return refusal("input")
		}
	}

	return nil
}
func argumentError(field string) error {
	e := publicerr.New(publicerr.InvalidInput, "Invalid request argument: "+field+".", "Use the declared type and limits for this field.", nil)
	e.Detail = "Check field: " + field
	return e
}

// renamedListArgument describes retired wire fields without accepting them.
func renamedListArgument(tool, field string) error {
	switch {
	case tool == "issue_list" && field == "working":
		return publicerr.New(publicerr.InvalidInput, "The working filter was removed.", "Use view=in-progress.", nil)
	case tool == "issue_list" && field == "work_status":
		return publicerr.New(publicerr.InvalidInput, "The work_status filter was removed.", "Use view to filter by observed work.", nil)
	case tool == "issue_update" && field == "work_status":
		return publicerr.New(publicerr.InvalidInput, "The work_status field was removed.", "Use issue lock --release to end a claim.", nil)
	case tool == "run_list" && field == "repos":
		return publicerr.New(publicerr.InvalidInput, "The repos filter was removed.", "Use repo, repeating it for multiple repositories.", nil)
	}
	return nil
}

func inputDecodeRefusal(tool string, err error) error {
	if hint := renamedListArgument(tool, strictjson.UnknownField(err)); hint != nil {
		return hint
	}
	return err
}

func logDefaults(v reflect.Value) {
	if v.FieldByName("SourceClose").Bool() {
		return
	}
	for _, name := range []string{"Pattern", "Context", "Offset", "ByteOffset", "SourceOffset", "Limit", "Tail"} {
		if !v.FieldByName(name).IsNil() {
			return
		}
	}
	tail, limit := true, 200
	v.FieldByName("Tail").Set(reflect.ValueOf(&tail))
	v.FieldByName("Limit").Set(reflect.ValueOf(&limit))
}

func exceedsBound(f inputField, v reflect.Value, bound inputBound) bool {
	n, ok := boundValue(v)
	if !ok {
		return false
	}
	if v.Kind() == reflect.Int && n == 0 && !f.required {
		return false
	}
	if bound.lower {
		return n < bound.value
	}
	return n > bound.value
}
func boundValue(v reflect.Value) (int64, bool) {
	switch v.Kind() {
	case reflect.Int, reflect.Int64:
		return v.Int(), true
	case reflect.Slice, reflect.String, reflect.Map:
		return int64(v.Len()), true
	}
	return 0, false
}

func repositoryField(format string, v reflect.Value) error {
	if v.Kind() == reflect.String && format == "repo" && v.String() != "" {
		return reponame.ValidateSelector(v.String())
	}
	if format == "repos" {
		for i := 0; i < v.Len(); i++ {
			if err := reponame.ValidateSelector(v.Index(i).String()); err != nil {
				return err
			}
		}
	}
	return nil
}

type inputBound struct {
	value int64
	lower bool
}
type inputField struct {
	name     string
	required bool
	format   string
	bounds   []inputBound
}

//nolint:gochecknoglobals // Immutable wire declaration metadata; decoded values are always checked afresh.
var inputTypes sync.Map

func inputFields(t reflect.Type) []inputField {
	if value, ok := inputTypes.Load(t); ok {
		return value.(func() []inputField)()
	}
	value, _ := inputTypes.LoadOrStore(t, sync.OnceValue(func() []inputField {
		fields := make([]inputField, t.NumField())
		for i := range fields {
			tag := t.Field(i).Tag
			field := inputField{name: strings.Split(tag.Get("json"), ",")[0], required: tag.Get("required") == "true", format: tag.Get("format")}
			for _, name := range []string{"min", "max", "minItems", "maxItems", "maxBytes"} {
				if text := tag.Get(name); text != "" {
					number, _ := strconv.ParseInt(text, 10, 64)
					field.bounds = append(field.bounds, inputBound{value: number, lower: name == "min" || name == "minItems"})
				}
			}
			fields[i] = field
		}
		return fields
	}))
	return value.(func() []inputField)()
}
