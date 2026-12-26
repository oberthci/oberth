package service_test

import (
	"cmp"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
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

func TestIssueWorkerDisplayOnClaimReads(t *testing.T) {
	for _, real := range []bool{false, true} {
		p := issueUpstreamPeople(t, real)
		issue := createTask(t, p, "origin", "Book an uplink")
		c := workerCaller()
		c.Actor.Identity = "dev-box-codex"
		c.PassiveRead = true
		p.f.store.Actors[c.Actor.Fingerprint] = c.Actor
		leaseClaim(t, p, c, apicontract.IssueLockArgs{ID: issue.ID, Host: "dev-box"})
		call, err := p.f.s.PrepareIssueList(t.Context(), c, apicontract.IssueListArgs{Workspace: true, Agent: "codex@dev-box"})
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Issues) != 1 || len(page.Suggestions.Agents) != 1 || page.Suggestions.Agents[0] != "codex@dev-box" {
			t.Fatalf("store=%t list error %v, suggestions %v", real, err, page.Suggestions.Agents)
		}
		many, err := p.f.s.PrepareIssueGetMany(t.Context(), c, apicontract.IssueGetManyArgs{IDs: []int64{issue.ID}})
		got, err := execute(t.Context(), many, err)
		if err != nil || len(got.Issues) != 1 || got.Issues[0].Issue == nil {
			t.Fatal("bulk read", err, got)
		}
		for _, v := range []model.Issue{page.Issues[0], leaseRead(t, p, c, issue.ID), *got.Issues[0].Issue} {
			checkClaimDisplay(t, v, c.Actor.Identity)
		}
	}
}

func checkClaimDisplay(t *testing.T, v model.Issue, owner string) {
	t.Helper()
	if v.Agent != "codex" || v.Host != "dev-box" || v.Lock == nil || v.Lock.Owner != owner || v.Lock.Agent != owner {
		t.Fatalf("agent %q host %q, lock %+v", v.Agent, v.Host, v.Lock)
	}
}

func TestIssueAgentAcrossHosts(t *testing.T) {
	for _, real := range []bool{false, true} {
		for _, label := range []string{"helper-a", ""} {
			checkIssueAgentAcrossHosts(t, real, label)
		}
	}
}

func checkIssueAgentAcrossHosts(t *testing.T, real bool, label string) {
	t.Helper()
	p := issueUpstreamPeople(t, real)
	c := workerCaller()
	c.PassiveRead = true
	for i, host := range []string{"node-a", "node-b"} {
		issue := createTask(t, p, "origin", "Work on "+host)
		vendor := []string{"chatgpt", "claude"}[i]
		leaseClaim(t, p, c, apicontract.IssueLockArgs{ID: issue.ID, Agent: label, Host: host, Vendor: vendor})
	}
	call, err := p.f.s.PrepareIssueList(t.Context(), c, apicontract.IssueListArgs{Workspace: true})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	assertIssueAgentAcrossHosts(t, page, real, cmp.Or(label, c.Actor.Identity))
}

func assertIssueAgentAcrossHosts(t *testing.T, page apicontract.IssuePage, real bool, label string) {
	t.Helper()
	a := page.Agents
	if a == nil || a.Count != 1 || a.ByVendor["claude"] != 1 || len(a.Rows) != 1 || page.Workspace.Counts.Agents != 1 || page.Workspace.Unassigned.Agents != 1 {
		t.Fatalf("store=%t agent=%q: expected one agent in list and workspace, got %+v and %+v", real, label, a, page.Workspace)
	}
	if row := a.Rows[0]; row.Agent != label || row.Host != "node-b" || row.Vendor != "claude" || len(row.Issues) != 2 {
		t.Fatalf("store=%t agent=%q: wrong display claim: %+v", real, label, row)
	}
}

func TestIssueAppendKeepsLeaseHostOutOfNote(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)
	for _, tc := range []struct{ agent, host, holderHost, header string }{
		{"helper-a", "", "node", "[helper-a · unverified]"},
		{"helper-a", "", "", "[helper-a · unverified]"},
		{"helper-a", "node-a", "node-a", "[helper-a · unverified]"},
		{"", "", "node", "[worker]"},
	} {
		task := createTask(t, p, "origin", "Start")
		var claim model.IssueLock
		if err := json.Unmarshal(m.call("issue_lock", apicontract.IssueLockArgs{ID: task.ID, Agent: tc.agent, Host: tc.holderHost}), &claim); err != nil {
			t.Fatal(err)
		}
		p.f.offset.Add(int64(time.Minute))
		raw := m.call("issue_append", apicontract.IssueAppendArgs{ID: task.ID, Agent: tc.agent, Host: tc.host, Text: "A note"})
		var result apicontract.IssueResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		if result.Issue == nil || result.Issue.Body != "Start\n\n"+tc.header+"\nA note" {
			t.Fatalf("note got the wrong header: %s", raw)
		}
		if result.Issue.Lock == nil || result.Issue.Lock.Host != tc.holderHost || !result.Issue.Lock.ExpiresAt.Equal(claim.ExpiresAt.Add(time.Minute)) {
			t.Fatalf("append did not renew the holder's lease: %s", raw)
		}
	}
}
