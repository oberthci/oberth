package service_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// Decode the public wire, independently of the producer's types.
type agentsListRow struct {
	Agent, Host, Vendor string
	Issues              []int64
	LastSeen            time.Time `json:"last_seen"`
}

func TestAgentsOnlineRowsMatchScopedClaims(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) { checkScopedAgentRows(t, real) })
	}
}

func checkScopedAgentRows(t *testing.T, real bool) {
	t.Helper()
	p := issueUpstreamPeople(t, real)
	first := createTask(t, p, "origin", "first")
	second := createTask(t, p, "origin", "second")
	registerIssueUpstream(t, p, "mirror")
	hidden := createTask(t, p, "mirror", "hidden")
	holder := workerCaller()
	holder.AgentVendor = "chatgpt"
	holder.PassiveRead = true
	for _, id := range []int64{first.ID, second.ID} {
		leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: id, Agent: "lane", Host: "node"})
	}
	expanded := holder.Actor
	expanded.Scope = []string{"origin", "mirror"}
	p.f.store.Actors[expanded.Fingerprint] = expanded
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: hidden.ID, Agent: "lane", Host: "node"})
	p.f.store.Actors[holder.Actor.Fingerprint] = holder.Actor
	p.f.offset.Add(int64(12 * time.Minute))
	last := createTask(t, p, "origin", "newer")
	holder.AgentVendor = "claude"
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: last.ID, Agent: "newer", Host: "runner"})
	want := []agentsListRow{
		{Agent: "newer", Host: "runner", Vendor: "claude", Issues: []int64{last.ID}, LastSeen: p.f.c.Now()},
		{Agent: "lane", Host: "node", Vendor: "chatgpt", Issues: []int64{second.ID, first.ID}, LastSeen: p.f.c.Now().Add(-12 * time.Minute)},
	}
	for _, q := range []apicontract.IssueListArgs{{Workspace: true, Limit: 1}, {Workspace: true, Limit: 1, View: "idle"}, {Workspace: true, Milestone: first.ID}, {Workspace: true, Query: "no matches"}} {
		call, err := p.f.s.PrepareIssueList(t.Context(), holder, q)
		page, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		checkAgentWireRows(t, page, want)
	}
	checkCompactAgentReads(t, p, holder)
	p.f.offset.Add(int64(model.IssueLeaseDuration))
	call, err := p.f.s.PrepareIssueList(t.Context(), holder, apicontract.IssueListArgs{})
	page, err := execute(t.Context(), call, err)
	if err != nil || page.Agents.Count != 0 {
		t.Fatal(page, err)
	}
}

func checkAgentWireRows(t *testing.T, page apicontract.IssuePage, want []agentsListRow) {
	t.Helper()
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Agents struct {
			Count    int
			ByVendor map[string]int `json:"by_vendor"`
			Rows     []agentsListRow
		}
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Agents.Count != len(want) || len(wire.Agents.Rows) != wire.Agents.Count {
		t.Fatalf("online count must equal agent rows: %s", raw)
	}
	if !reflect.DeepEqual(wire.Agents.Rows, want) {
		t.Fatalf("agent facts/order: got %+v, want %+v", wire.Agents.Rows, want)
	}
	if !reflect.DeepEqual(wire.Agents.ByVendor, map[string]int{"chatgpt": 1, "claude": 1}) {
		t.Fatal(wire.Agents)
	}
}

func checkCompactAgentReads(t *testing.T, p *peopleFixture, holder apicontract.Caller) {
	t.Helper()
	for _, variant := range []struct{ web, workspace bool }{{false, false}, {false, true}, {true, false}} {
		web, workspace := variant.web, variant.workspace

		holder.PassiveRead = web
		call, err := p.f.s.PrepareIssueList(t.Context(), holder, apicontract.IssueListArgs{Workspace: workspace, Limit: 1})
		page, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(page.Agents)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if _, ok := fields["rows"]; ok {
			t.Fatalf("non-web-workspace read sent agent rows (web=%t workspace=%t): %s", web, workspace, raw)
		}
		if page.Agents.Count != 2 {
			t.Fatal("compact read changed count", page.Agents)
		}
	}
}
