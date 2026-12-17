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
	roots := []reflect.Type{}
	for _, d := range append(apicontract.Definitions(apicontract.Bindings{}), apicontract.ViewDefinitions(apicontract.Views{})...) {
		roots = append(roots, d.ResultType)
	}
	got := adviceResponseMaps(roots...)
	// Arguments belong to an already recognized call and are never projected recursively.
	want := []string{"stepmodel.NextStep.Arguments"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("response maps need an advice projection decision: got %q; want %q", got, want)
	}
}

func adviceResponseMaps(roots ...reflect.Type) []string {
	seen := map[reflect.Type]bool{}
	maps := map[string]bool{}
	var visit func(reflect.Type, string)
	visit = func(typ reflect.Type, path string) {
		typ = responseValueType(typ)
		if typ.Kind() == reflect.Map && typ.Key().Kind() == reflect.String && adviceMapValue(typ.Elem()) {
			maps[path] = true
		}
		if seen[typ] {
			return
		}
		seen[typ] = true
		switch typ.Kind() {
		case reflect.Map, reflect.Array, reflect.Slice:
			visit(typ.Elem(), path+"[]")
		case reflect.Struct:
			for _, f := range responseJSONFields(typ) {
				visit(f.Type, typ.String()+"."+f.Name)
			}
		}
	}
	for _, typ := range roots {
		visit(typ, typ.String())
	}
	out := []string{}
	for path := range maps {
		out = append(out, path)
	}
	slices.Sort(out)
	return out
}

func responseValueType(typ reflect.Type) reflect.Type {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ
}

func adviceMapValue(typ reflect.Type) bool {
	typ = responseValueType(typ)
	if typ == reflect.TypeFor[json.RawMessage]() {
		return true
	}
	switch typ.Kind() {
	case reflect.Map, reflect.Interface:
		return true
	case reflect.Struct:
		fields := map[string]bool{}
		for _, f := range responseJSONFields(typ) {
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
	for _, f := range reflect.VisibleFields(typ) {
		if f.PkgPath == "" && strings.Split(f.Tag.Get("json"), ",")[0] != "-" {
			fields = append(fields, f)
		}
	}
	return fields
}

func TestAdviceMapInventoryDetectsFutureResponseLocations(t *testing.T) {
	type call struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	type embedded struct{ call }
	type response struct {
		Future *map[string]embedded `json:"future"`
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[map[string]call](), reflect.TypeFor[*map[string]call](), reflect.TypeFor[map[string]embedded](), reflect.TypeFor[response]()} {
		if len(adviceResponseMaps(typ)) == 0 {
			t.Fatal("guard missed future response map", typ)
		}
	}
}
