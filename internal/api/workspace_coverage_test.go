package api_test

import (
	"encoding/csv"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// The audit is a fixture, not a second model: new model/wire fields must acquire
// an explicit read path and ownership classification before this test passes.
func TestWorkspaceMCPCoverage(t *testing.T) {
	rows := workspaceAudit(t)
	definitions := map[string]apicontract.Definition{}
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		definitions[d.Name] = d
	}
	models := map[string]reflect.Type{}
	workspaceModels(reflect.TypeFor[model.Issue](), models)
	workspaceModels(reflect.TypeFor[apicontract.IssuePage](), models)
	covered := map[string]map[string][]string{}
	for _, row := range rows[1:] {
		writes := checkWorkspaceRow(t, row, definitions, models)
		if covered[row[1]] == nil {
			covered[row[1]] = map[string][]string{}
		}
		for _, field := range strings.Fields(row[2]) {
			if _, duplicate := covered[row[1]][field]; duplicate {
				t.Fatalf("duplicate %s.%s", row[1], field)
			}
			covered[row[1]][field] = writes
		}
	}
	for name, typ := range models {
		for _, field := range ownWorkspaceFields(typ) {
			if _, ok := covered[name][field]; !ok {
				t.Errorf("no MCP audit path for %s.%s", name, field)
			}
			delete(covered[name], field)
		}
		if len(covered[name]) != 0 {
			t.Errorf("obsolete fields for %s: %v", name, covered[name])
		}
	}
	checkWorkspaceInputs(t)
}

func workspaceAudit(t *testing.T) [][]string {
	t.Helper()
	data, err := os.Open("../apicontract/testdata/workspace-coverage.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	reader := csv.NewReader(data)
	reader.Comma = '\t'
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}

	return rows
}

func checkWorkspaceRow(t *testing.T, row []string, definitions map[string]apicontract.Definition, models map[string]reflect.Type) []string {
	t.Helper()
	typ, ok := models[row[1]]
	if !ok {
		t.Fatalf("unknown model: %s", row[1])
	}
	read := definitions[row[3]]
	reachable := map[string]reflect.Type{}
	workspaceModels(read.ResultType, reachable)
	if reachable[row[1]] != typ || read.Mutation || read.Command != row[5] {
		t.Fatalf("invalid read path: %v", row)
	}
	if row[7] == "" {
		t.Fatalf("missing ownership: %v", row)
	}
	writes := strings.Split(row[4], ",")
	if row[4] != "-" {
		commands := strings.Split(row[6], ",")
		if len(commands) != len(writes) {
			t.Fatal(row)
		}
		for i, name := range writes {
			d := definitions[name]
			if !d.Mutation || d.Command != commands[i] {
				t.Fatalf("invalid write path: %v", row)
			}
		}
	}
	return writes
}

func workspaceModels(typ reflect.Type, out map[string]reflect.Type) {
	if typ == nil {
		return
	}
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ == reflect.TypeFor[time.Time]() || out[typ.Name()] != nil {
		return
	}
	out[typ.Name()] = typ
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.Anonymous || f.Tag.Get("json") != "-" && !webIssuePageField(typ, f) {
			workspaceModels(f.Type, out)
		}
	}
}

func ownWorkspaceFields(typ reflect.Type) []string {
	var fields []string
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if !f.Anonymous && name != "" && name != "-" && !webIssuePageField(typ, f) {
			fields = append(fields, name)
		}
	}
	return fields
}

func webIssuePageField(t reflect.Type, f reflect.StructField) bool {
	return t == reflect.TypeFor[apicontract.IssuePage]() && f.Tag.Get("schema") == "-"
}

func checkWorkspaceInputs(t *testing.T) {
	t.Helper()
	r, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	schemas := map[string]apicontract.Schema{}
	for _, tool := range listTools(t, r, admin()) {
		schemas[tool.Name] = tool.InputSchema["properties"].(apicontract.Schema)
	}
	// Patch fields are authored or CAS selectors. The body hash is an internal
	// store compare-and-swap, never a public authored field.
	for _, name := range ownWorkspaceFields(reflect.TypeFor[model.IssuePatch]()) {
		if name != "expected_body_sha256" && schemas["issue_update"][name] == nil {
			t.Errorf("authored patch field lacks MCP write: %s", name)
		}
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[apicontract.IssueListArgs](), reflect.TypeFor[model.IssueFilter]()} {
		for _, name := range ownWorkspaceFields(typ) {
			if schemas["issue_list"][name] == nil {
				t.Errorf("workspace selector lacks MCP read: %s", name)
			}
		}
	}
}
