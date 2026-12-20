package api_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/api"
)

func TestIssueRetiredArgumentsRefused(t *testing.T) {
	f := setup(t, nil)
	registry, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"stale", "exclude_stale", "stale_after", "active_stale_after"} {
		value := any(true)
		if field == "stale_after" || field == "active_stale_after" {
			value = "1h"
		}
		raw, _ := json.Marshal(map[string]any{field: value})
		if _, err := registry.Invoke(t.Context(), admin(), "issue_list", raw); err == nil {
			t.Fatal("MCP accepted removed field", field)
		}
		response := request(f, "GET", "/api/issues?"+field+"=true", nil)
		if response.Code != 400 {
			t.Fatal("web accepted removed field", field, response.Code)
		}
	}
	for _, tool := range []string{"issue_get", "issue_get_many"} {
		q := map[string]any{"stale_after": "1h"}
		if tool == "issue_get" {
			q["id"] = 1
		} else {
			q["ids"] = []int{1}
		}
		raw, _ := json.Marshal(q)
		if _, err := registry.Invoke(t.Context(), admin(), tool, raw); err == nil {
			t.Fatal("MCP read accepted removed window", tool)
		}
	}
}

func TestMCPIssueViewWords(t *testing.T) {
	page := apicontract.IssuePage{Issues: []model.Issue{}, Total: 5}
	for i, view := range []string{"in-progress", "idle", "todo", "backlog", "closed"} {
		page.Issues = append(page.Issues, model.Issue{ID: int64(i + 1), View: view})
		page.Counts.CountIssue(view, 1)
	}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: page}
	})
	reply := rpc(f, "issue_list", map[string]any{})
	assertSuccess(t, reply)
	var wire struct {
		Result struct{ StructuredContent apicontract.IssuePage }
	}
	if err := json.Unmarshal(reply.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	got := wire.Result.StructuredContent
	if got.Total != page.Total || !reflect.DeepEqual(got.Issues, page.Issues) || !reflect.DeepEqual(got.Counts.Views, page.Counts.Views) {
		t.Fatal("MCP changed derived words or counts", reply.Body.String())
	}
}
