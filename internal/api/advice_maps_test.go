package api_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

// A response map can choose an advice key. Inventory every map whose values
// can have the call shape; a new one needs an explicit projection decision.
func TestAdviceResponseMapInventory(t *testing.T) {
	seen := map[reflect.Type]bool{}
	maps := []string{}
	var visit func(reflect.Type)
	visit = func(typ reflect.Type) {
		if typ == nil || seen[typ] {
			return
		}
		seen[typ] = true
		switch typ.Kind() {
		case reflect.Pointer, reflect.Array, reflect.Slice:
			visit(typ.Elem())
		case reflect.Map:
			visit(typ.Elem())
		case reflect.Struct:
			for _, f := range responseJSONFields(typ) {
				if f.Type.Kind() == reflect.Map && f.Type.Key().Kind() == reflect.String && adviceMapValue(f.Type.Elem()) {
					maps = append(maps, typ.String()+"."+f.Name)
				}
				visit(f.Type)
			}
		}
	}
	for _, d := range append(apicontract.Definitions(apicontract.Bindings{}), apicontract.ViewDefinitions(apicontract.Views{})...) {
		visit(d.ResultType)
	}
	slices.Sort(maps)
	// Arguments belong to an already recognized call and are never projected recursively.
	want := []string{"stepmodel.NextStep.Arguments"}
	if !reflect.DeepEqual(maps, want) {
		t.Fatalf("response maps need an advice projection decision: got %q; want %q", maps, want)
	}
}

func adviceMapValue(typ reflect.Type) bool {
	if typ == reflect.TypeFor[json.RawMessage]() {
		return true
	}
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch typ.Kind() {
	case reflect.Map, reflect.Interface:
		return true
	case reflect.Struct:
		fields := map[string]bool{}
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "" {
				name = f.Name
			}
			fields[strings.ToLower(name)] = true
		}
		return fields["name"] && fields["arguments"]
	}
	return false
}

func TestAdviceMapInventoryDetectsFutureCallValues(t *testing.T) {
	type futureCall struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[futureCall](), reflect.TypeFor[*futureCall](), reflect.TypeFor[map[string]any](), reflect.TypeFor[any](), reflect.TypeFor[json.RawMessage]()} {
		if !adviceMapValue(typ) {
			t.Fatal("guard missed future call-shaped map values", typ)
		}
	}
	if adviceMapValue(reflect.TypeFor[int]()) {
		t.Fatal("scalar count map treated as advice")
	}
}

func responseJSONFields(typ reflect.Type) []reflect.StructField {
	fields := []reflect.StructField{}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.PkgPath == "" && strings.Split(f.Tag.Get("json"), ",")[0] != "-" {
			fields = append(fields, f)
		}
	}
	return fields
}
