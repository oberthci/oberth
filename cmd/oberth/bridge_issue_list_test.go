package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestReviewMCPIssueListMachineShapeUnchanged(t *testing.T) {
	b := fake.Bindings()
	b.IssueList.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: apicontract.IssuePage{Issues: []model.Issue{{ID: 1, Milestones: []int64{7, 9}, State: model.IssueOpen, WorkStatus: model.IssueWorkStatus(""), Title: "task", ShortTitle: "Brief name", Body: "body-SENTINEL"}}, Total: 1}}
	a, diag := boundMCPApplication(t, b)
	encoder, decoder := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
	var reply struct {
		Result struct {
			Content    []struct{ Type, Text string }
			Structured json.RawMessage `json:"structuredContent"`
		}
		Error json.RawMessage
	}
	for _, request := range []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "server/discover"},
		{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "issue_list", "arguments": map[string]any{}}},
	} {
		reply.Result.Structured = nil
		reply.Result.Content = nil
		if encoder.Encode(modernMCPFrame(request)) != nil || decoder.Decode(&reply) != nil || reply.Error != nil {
			t.Fatalf("bridge refused %v: %s", request["method"], diag.String())
		}
	}
	if reply.Result.Structured == nil || len(reply.Result.Content) != 1 {
		t.Fatalf("issue_list machine reply changed: structuredContent present=%v, text blocks=%d (released: true, 1)", reply.Result.Structured != nil, len(reply.Result.Content))
	}
	assertIssueMachinePayload(t, reply.Result.Structured, reply.Result.Content[0].Text)
}

func assertIssueMachinePayload(t *testing.T, structured json.RawMessage, text string) {
	t.Helper()
	if !bytes.Equal(structured, []byte(text)) {
		t.Fatal("issue list payload copies differ")
	}
	var page apicontract.IssuePage
	if err := json.Unmarshal(structured, &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Issues) != 1 || page.Issues[0].ID != 1 || page.Issues[0].Body != "body-SENTINEL" || page.Issues[0].ShortTitle != "Brief name" || page.Issues[0].Title != "task" || !slices.Equal(page.Issues[0].Milestones, []int64{7, 9}) {
		t.Fatal("issue list data changed", page)
	}
}
