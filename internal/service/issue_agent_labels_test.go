package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Two helpers of one identity share one MCP connection and name their own
// agent labels: the web agents count and rows show two connected agents (#2614).
func TestHelpersOnOneConnectionAreTwoAgents(t *testing.T) {
	page := helperLabelPage(t)
	if page.Agents == nil || page.Agents.Count != 2 || page.Agents.ByVendor["claude"] != 2 || len(page.Agents.Rows) != 2 {
		t.Fatalf("two labels under one identity must be two agents: %+v", page.Agents)
	}
	for _, row := range page.Agents.Rows {
		if row.Agent != "helper-a" && row.Agent != "helper-b" || row.State != "connected" || len(row.Issues) != 1 {
			t.Fatalf("helper row lost its label or its connection: %+v", row)
		}
	}
}

func helperLabelPage(t *testing.T) apicontract.IssuePage {
	t.Helper()
	p := people(t)
	m := newLeaseMCP(t, p)
	for _, agent := range []string{"helper-a", "helper-b"} {
		issue := createTask(t, p, "origin", "Work for "+agent)
		var lock struct{ Agent, Owner string }
		if err := json.Unmarshal(m.call("issue_lock", apicontract.IssueLockArgs{ID: issue.ID, Agent: agent, Host: "node", Vendor: "claude"}), &lock); err != nil || lock.Agent != agent || lock.Owner != "worker" {
			t.Fatalf("lock lost the given label: %+v %v", lock, err)
		}
	}
	meta := apicontract.ClientMetadata()
	meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
	var page apicontract.IssuePage
	if err := json.Unmarshal(m.callWithMetadata("issue_list", apicontract.IssueListArgs{Workspace: true}, meta), &page); err != nil {
		t.Fatal(err)
	}
	return page
}
