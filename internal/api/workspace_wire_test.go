package api_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Populate optional fields from the actual types, including future additions.
// A custom marshaler adding keys must also declare them in the wire contract.
func TestWorkspaceMCPWireFields(t *testing.T) {
	issue := workspaceValue(reflect.TypeFor[model.Issue]()).Interface().(model.Issue)
	page := workspaceValue(reflect.TypeFor[apicontract.IssuePage]()).Interface().(apicontract.IssuePage)
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.IssueGet.Handler = &fake.Handler[apicontract.IssueGetArgs, model.Issue]{Value: issue}
		b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	})
	for _, test := range []struct {
		name  string
		value any
	}{{"issue_get", issue}, {"issue_list", page}} {
		args := map[string]any{"workspace": true}
		if test.name == "issue_get" {
			args = map[string]any{"id": 1, "activity": "6h"}
		}
		response := rpc(f, test.name, args)
		assertSuccess(t, response)
		var wire struct {
			Result struct {
				Content json.RawMessage `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
			t.Fatal(err)
		}
		expected, err := json.Marshal(test.value)
		if err != nil {
			t.Fatal(err)
		}
		var want, got any
		if err = json.Unmarshal(expected, &want); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(wire.Result.Content, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s lost workspace fields: %s", test.name, wire.Result.Content)
		}
	}
	models := map[string]reflect.Type{}
	workspaceModels(reflect.TypeFor[apicontract.IssuePage](), models)
	for _, typ := range models {
		checkWorkspaceWireKeys(t, typ)
	}
}

func checkWorkspaceWireKeys(t *testing.T, typ reflect.Type) {
	t.Helper()
	raw, err := json.Marshal(workspaceValue(typ).Interface())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, arg := range apicontract.Arguments(typ) {
		delete(fields, arg.Name)
	}
	if len(fields) != 0 {
		t.Fatalf("%s has undeclared JSON keys: %v", typ, fields)
	}
}

func workspacePrimitive(typ reflect.Type) (reflect.Value, bool) {
	switch typ {
	case reflect.TypeFor[stepmodel.NextStep]():
		return reflect.ValueOf(stepmodel.NextStep{Name: "run_list", Arguments: map[string]any{}, Before: "sample", Message: "sample"}), true
	case reflect.TypeFor[time.Time]():
		return reflect.ValueOf(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)), true
	}
	return reflect.Value{}, false
}

func workspaceValue(typ reflect.Type) reflect.Value {
	if value, ok := workspacePrimitive(typ); ok {
		return value
	}
	v := reflect.New(typ).Elem()
	switch typ.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(typ.Elem()))
		v.Elem().Set(workspaceValue(typ.Elem()))
	case reflect.Slice:
		v.Set(reflect.MakeSlice(typ, 1, 1))
		v.Index(0).Set(workspaceValue(typ.Elem()))
	case reflect.Map:
		v.Set(reflect.MakeMap(typ))
		v.SetMapIndex(workspaceValue(typ.Key()), workspaceValue(typ.Elem()))
	case reflect.Struct:
		for i := 0; i < typ.NumField(); i++ {
			if typ.Field(i).Tag.Get("json") != "-" {
				v.Field(i).Set(workspaceValue(typ.Field(i).Type))
			}
		}
	case reflect.String:
		v.SetString("sample")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint64:
		v.SetUint(1)
	}
	return v
}

func TestWorkspaceIncompleteCountsMatchMCPSchema(t *testing.T) {
	counts := model.IssueCounts{DeliveryIncomplete: true, Open: 1}
	page := apicontract.IssuePage{DeliveryIncomplete: true, Issues: []model.Issue{}, Counts: counts,
		Workspace: &model.IssueWorkspace{Counts: counts, Unassigned: counts,
			Milestones: []model.MilestoneProgress{{Counts: &counts}}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	})
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	response := rpc(f, "issue_list", map[string]any{"workspace": true})
	assertSuccess(t, response)
	var wire struct {
		Result struct {
			Content json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"merged", "released"} {
		if strings.Count(string(wire.Result.Content), `"`+field+`":null`) != 4 {
			t.Fatal("unknown counts became numbers", string(wire.Result.Content))
		}
	}
	for _, tool := range listTools(t, r, admin()) {
		if tool.Name != "issue_list" {
			continue
		}
		raw, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema map[string]any
		var value any
		if err = json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(wire.Result.Content, &value); err != nil {
			t.Fatal(err)
		}
		if errs := secondSchemaErrors(schema, value, "$"); len(errs) != 0 {
			t.Fatal(errs)
		}
	}
}
