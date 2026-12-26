package api

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueWorkerDisplayOnBooking(t *testing.T) {
	lease := stateport.AgentLeaseObservation{AgentLease: stateport.AgentLease{
		Key: "lease", Label: model.IssueSession{Owner: "dev-box-agy", Agent: "dev-box-agy", Host: "dev-box"},
	}}
	raw, ok := bookedAgent(lease, apicontract.AgentRosterQuery{})
	if !ok || raw.Agent != lease.Label.Owner || raw.WorkerLabel() != "agy@dev-box" {
		t.Fatal("booking changed identity or filter label", raw)
	}
	helper := bookedClaimAgent(raw, lease, "test-codex")
	if helper.WorkerLabel() != "test-codex@dev-box" {
		t.Fatal("helper lost its explicit label", helper)
	}
	rows := model.OnlineAgents(map[string]model.OnlineAgent{lease.Key: raw}, true).Rows
	if len(rows) != 1 || rows[0].Agent != "agy" || rows[0].Host != "dev-box" {
		t.Fatal("incorrect visible booking", rows)
	}
}

// A live claim counts its agent once, in the scope of the reader (#2647).
func TestRosterClaimsWithoutALiveLease(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	lease := stateport.AgentLeaseObservation{AgentLease: stateport.AgentLease{Key: "lease", Label: model.IssueSession{Owner: "worker", Agent: "lane", Host: "node"}}}
	claim := func(id int64, agent, host string, change func(*stateport.AgentClaim)) stateport.AgentClaim {
		v := stateport.AgentClaim{Issue: id, Upstream: "origin", Repo: "origin/team/widget",
			Lock: model.IssueLock{Owner: "worker", Agent: agent, Host: host, AcquiredAt: now, ExpiresAt: now.Add(time.Hour)}}
		if change != nil {
			change(&v)
		}
		return v
	}
	q := apicontract.AgentRosterQuery{Scope: stateport.IssueScope{Upstreams: []string{"origin"}}, Now: now, Claims: []stateport.AgentClaim{
		claim(1, "lane", "node", nil),
		claim(2, "lane", "", nil),
		claim(3, "lane", "other-node", nil),
		claim(4, "run-kept", "node", func(v *stateport.AgentClaim) { v.Lock.ExpiresAt, v.Lock.RunLive = now.Add(-time.Minute), true }),
		claim(5, "expired", "node", func(v *stateport.AgentClaim) { v.Lock.ExpiresAt = now }),
		claim(6, "ended", "node", func(v *stateport.AgentClaim) { v.Lock.EndedAt = &now }),
		claim(7, "hidden", "node", func(v *stateport.AgentClaim) { v.Upstream, v.Repo = "mirror", "mirror/team/widget" }),
		claim(8, "lane", "node", func(v *stateport.AgentClaim) { v.Lock.Owner = "stranger" }),
	}}
	rows := map[string]model.OnlineAgent{"lease": {State: "connected", Agent: "lane", Host: "node"}}
	unbooked := addBookedHelpers(rows, nil, q)
	addClaimAgents(rows, []stateport.AgentLeaseObservation{lease}, unbooked, now)
	sortRosterIssues(rows)
	got := map[string][]int64{}
	for key, row := range rows {
		got[key+" "+row.State] = row.Issues
	}
	want := map[string][]int64{"lease connected": {2, 1}, "worker\x00lane gone": {3}, "worker\x00run-kept gone": {4}, "stranger\x00lane gone": {8}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("roster %v, want %v", got, want)
	}
}
