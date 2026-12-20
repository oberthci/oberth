package api_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueWorkspaceMCPArguments(t *testing.T) {
	issues := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Views.Issues.Handler = issues })
	assertSuccess(t, rpc(f, "issue_create", map[string]any{"title": "release", "body": "description", "kind": "milestone", "upstream": "global", "milestones": []int64{7}, "due": "2026-12-31", "labels": []string{"ready"}}))
	created, _, _ := f.bindings.IssueCreate.Handler.(*fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]).Observed()
	q := created[0]
	if q.Kind != "milestone" || len(q.Milestones) == 0 || q.Milestones[0] != 7 || q.Due == nil || *q.Due != "2026-12-31" {
		t.Fatal(q)
	}
	if !slices.Equal(q.Labels, []string{"ready"}) {
		t.Fatal(q)
	}
	assertSuccess(t, rpc(f, "issue_list", map[string]any{"milestone": 7, "label": []string{"ready"}, "kind": "manual", "workspace": true, "workspace_milestone": 7, "unassigned": true, "upstreams": []string{"origin"}}))
	listed, _, _ := f.bindings.IssueList.Handler.(*fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]).Observed()
	want := apicontract.IssueListArgs{Milestone: 7, Labels: []string{"ready"}, Kind: "manual", Workspace: true, WorkspaceMilestone: 7, Unassigned: true, Upstreams: []string{"origin"}}
	if !reflect.DeepEqual(listed[0], want) {
		t.Fatal(listed)
	}
	assertSuccess(t, request(f, "GET", "/api/issues?milestone=7&label=ready&view=idle", nil))
	web, _, _ := issues.Observed()
	if web[0].View != "idle" {
		t.Fatal("HTTP selector was dropped", web)
	}
}

func TestIssueWorkspaceMCPClearAndNull(t *testing.T) {
	f := setup(t, nil)
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"id":1,"labels":[],"milestones":[],"due":""}`, `{"id":1,"labels":null,"milestones":null,"due":null}`} {
		if _, err := r.Invoke(t.Context(), admin(), "issue_update", []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	inputs, _, _ := f.bindings.IssueUpdate.Handler.(*fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]).Observed()
	clear, absent := inputs[0], inputs[1]
	if clear.Labels == nil || clear.Milestones == nil || len(clear.Milestones) != 0 || clear.Due == nil || *clear.Due != "" {
		t.Fatal("clear lost", clear)
	}
	if absent.Labels != nil || len(absent.Milestones) != 0 || absent.Due != nil {
		t.Fatal("null gained presence", absent)
	}
}

func TestIssueWorkspaceListOptionalMilestone(t *testing.T) {
	f := setup(t, nil)
	for _, args := range []map[string]any{{}, {"milestone": 0}, {"label": []string{"ready"}}} {
		assertSuccess(t, rpc(f, "issue_list", args))
	}
	for _, path := range []string{"/api/issues", "/api/issues?milestone=0", "/api/issues?label=ready"} {
		assertSuccess(t, request(f, "GET", path, nil))
	}
}

func TestIssueWorkspaceMCPBounds(t *testing.T) {
	for _, test := range []struct {
		tool string
		args map[string]any
	}{
		{"issue_update", map[string]any{"id": 1, "milestone": -1}},
		{"issue_list", map[string]any{"milestone": -1}},
		{"issue_list", map[string]any{"workspace_milestone": -1}},
		{"issue_create", map[string]any{"title": "task", "body": "body", "labels": []string{"a", "b", "c", "d", "e", "f", "g"}}},
		{"issue_update", map[string]any{"id": 1, "labels": []string{"a", "b", "c", "d", "e", "f", "g"}}},
		{"issue_update", map[string]any{"id": 1, "labels": "text"}},
	} {
		f := setup(t, nil)
		if w := rpc(f, test.tool, test.args); !strings.Contains(w.Body.String(), `"isError":true`) {
			t.Fatal(w.Body.String())
		}
	}
}

func TestIssueLabelsRejectIncrementalArguments(t *testing.T) {
	for _, tool := range []string{"issue_create", "issue_update"} {
		for _, field := range []string{"add_labels", "remove_labels"} {
			f := setup(t, nil)
			args := map[string]any{field: []string{"ready"}}
			if tool == "issue_create" {
				args["title"], args["body"] = "task", "body"
			} else {
				args["id"] = 1
			}
			if got := rpc(f, tool, args); !strings.Contains(got.Body.String(), "A JSON field is unknown.") {
				t.Fatal("incremental labels accepted", tool, field, got.Body.String())
			}
		}
	}
}

func TestMilestoneMCPGuidance(t *testing.T) {
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		if d.Name == "issue_create" || d.Name == "issue_update" {
			for _, field := range []string{"milestone", "due"} {
				if !strings.Contains(d.Description, field) {
					t.Errorf("%s description omits %s", d.Name, field)
				}
			}
		}
	}
	text := servedSkillText(t, setup(t, nil))
	for _, phrase := range []string{
		`issue_create {"title":"Release","body":"Plan","kind":"milestone","due":"2026-12-31"}`,
		`issue_update {"id":2,"milestones":[1]}`,
		"[] clears", "due empty clears", "kind is create-only",
	} {
		if !strings.Contains(text, phrase) {
			t.Errorf("milestone guidance omits %s", phrase)
		}
	}
}

func TestMilestoneReplacementSchemaAllowsNull(t *testing.T) {
	f := setup(t, nil)
	reg, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listTools(t, reg, admin()) {
		if tool.Name != "issue_update" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for _, value := range []any{nil, []any{}, []any{float64(2)}} {
			if errs := secondSchemaErrors(schema, map[string]any{"id": float64(1), "milestones": value}, "$"); len(errs) > 0 {
				t.Fatal(value, errs)
			}
		}
		return
	}
	t.Fatal("issue_update schema is absent")
}
