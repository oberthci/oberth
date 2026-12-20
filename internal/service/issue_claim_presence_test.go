package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueAgentsCountOnlyLiveClaims(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)

	checkIssueClaimCount(t, m, 0)
	first := createTask(t, p, "origin", "CLI claim")
	cli := workerCaller()
	cli.CredentialID = "lease-credential"
	call, err := p.f.s.PrepareIssueLock(t.Context(), cli, apicontract.IssueLockArgs{ID: first.ID, Agent: "cli", Host: "node"})
	if _, err := execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	checkIssueClaimCount(t, m, 1) // The same worker's unclaimed bridge must not add another agent.
	second := createTask(t, p, "origin", "bridge claim")
	third := createTask(t, p, "origin", "same bridge claimant")
	m.claim(second.ID)
	m.claim(third.ID)
	checkIssueClaimCount(t, m, 2) // Several claims by one session count once.
	for _, id := range []int64{second.ID, third.ID} {
		m.call("issue_lock", apicontract.IssueLockArgs{ID: id, Agent: "lane", Host: "node", Release: true})
	}
	checkIssueClaimCount(t, m, 1)
	p.f.offset.Add(int64(model.IssueLeaseDuration + time.Minute))
	checkIssueClaimCount(t, m, 0) // The list call starts a new bridge generation, but claims stay expired.
}

func checkIssueClaimCount(t *testing.T, m *leaseMCP, want int) {
	t.Helper()
	for _, q := range []apicontract.IssueListArgs{{}, {Limit: 1, View: "in-progress"}, {Workspace: true}} {
		var page apicontract.IssuePage
		if err := json.Unmarshal(m.call("issue_list", q), &page); err != nil {
			t.Fatal(err)
		}
		if page.Agents == nil || page.Agents.Count != want || len(page.Agents.Rows) != 0 || (want > 0 && page.Agents.ByVendor["other"] != want) {
			t.Errorf("agents for %+v = %+v, want %d live claimants", q, page.Agents, want)
		}
	}
	var hidden apicontract.IssuePage
	if err := json.Unmarshal(m.call("issue_list", map[string]any{"upstreams": []string{}}), &hidden); err != nil {
		t.Fatal(err)
	}
	if hidden.Agents == nil || hidden.Agents.Count != 0 || len(hidden.Agents.ByVendor) != 0 {
		t.Fatal("empty upstream selection exposed agents", hidden.Agents)
	}
}

func TestBridgeEOFReleaseDurableWithoutPresence(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)
	first := createTask(t, p, "origin", "bridge-owned work")
	second := createTask(t, p, "origin", "same bridge generation")
	m.claim(first.ID)
	m.claim(second.ID)
	p.f.offset.Add(int64(time.Minute))
	end := p.f.c.Now()
	m.call(apicontract.SessionEndMethod, nil)
	// Read without transport observations: EOF itself must commit every matching lease end.
	for _, id := range []int64{first.ID, second.ID} {
		issue, err := p.state.Issue(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		lock := issue.Lock
		if lock == nil {
			lock = issue.LastWorker
		}
		if lock == nil || lock.EndedAt == nil || !lock.EndedAt.Equal(end) || lock.Live(end) {
			t.Fatalf("EOF did not durably end issue %d: %+v", id, lock)
		}
	}
	m.server.BeginDrain()
	m = newLeaseMCP(t, p)
	var page apicontract.IssuePage
	if err := json.Unmarshal(m.call("issue_list", apicontract.IssueListArgs{View: "in-progress"}), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Issues) != 0 || page.Agents == nil || page.Agents.Count != 0 {
		t.Fatal("EOF claims revived after restart", page)
	}
}
