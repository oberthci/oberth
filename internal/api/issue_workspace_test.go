package api_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueWorkspaceMCPArguments(t *testing.T) {
	f := setup(t, nil)
	assertSuccess(t, rpc(f, "issue_create", map[string]any{"title": "release", "body": "description", "kind": "milestone", "upstream": "global", "milestone": 7, "due": "2026-12-31", "labels": []string{"ready"}, "add_labels": []string{"next"}, "remove_labels": []string{"ready"}}))
	created, _, _ := f.bindings.IssueCreate.Handler.(*fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]).Observed()
	q := created[0]
	if q.Kind != "milestone" || q.Milestone == nil || *q.Milestone != 7 || q.Due == nil || *q.Due != "2026-12-31" {
		t.Fatal(q)
	}
	if !slices.Equal(q.Labels, []string{"ready"}) || !slices.Equal(q.AddLabels, []string{"next"}) || !slices.Equal(q.RemoveLabels, []string{"ready"}) {
		t.Fatal(q)
	}
	assertSuccess(t, rpc(f, "issue_list", map[string]any{"milestone": 7, "label": "ready", "kind": "manual"}))
	listed, _, _ := f.bindings.IssueList.Handler.(*fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]).Observed()
	if listed[0].Milestone != 7 || listed[0].Label != "ready" {
		t.Fatal(listed)
	}
	assertSuccess(t, request(f, "GET", "/api/issues?milestone=7&label=ready", nil))
}

func TestIssueWorkspaceMCPClearAndNull(t *testing.T) {
	f := setup(t, nil)
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"id":1,"labels":[],"milestone":0,"due":""}`, `{"id":1,"labels":null,"milestone":null,"due":null}`} {
		if _, err := r.Invoke(t.Context(), admin(), "issue_update", []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	inputs, _, _ := f.bindings.IssueUpdate.Handler.(*fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]).Observed()
	clear, absent := inputs[0], inputs[1]
	if clear.Labels == nil || clear.Milestone == nil || *clear.Milestone != 0 || clear.Due == nil || *clear.Due != "" {
		t.Fatal("clear lost", clear)
	}
	if absent.Labels != nil || absent.Milestone != nil || absent.Due != nil {
		t.Fatal("null gained presence", absent)
	}
}

func TestIssueWorkspaceListOptionalMilestone(t *testing.T) {
	f := setup(t, nil)
	for _, args := range []map[string]any{{}, {"milestone": 0}, {"label": "ready"}} {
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
		{"issue_create", map[string]any{"title": "task", "body": "body", "labels": []string{"a", "b", "c", "d", "e", "f", "g"}}},
		{"issue_update", map[string]any{"id": 1, "add_labels": []string{"a", "b", "c", "d", "e", "f", "g"}}},
		{"issue_update", map[string]any{"id": 1, "remove_labels": []string{"a", "b", "c", "d", "e", "f", "g"}}},
		{"issue_update", map[string]any{"id": 1, "labels": "text"}},
	} {
		f := setup(t, nil)
		if w := rpc(f, test.tool, test.args); !strings.Contains(w.Body.String(), `"isError":true`) {
			t.Fatal(w.Body.String())
		}
	}
}
