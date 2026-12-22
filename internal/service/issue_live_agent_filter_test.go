package service_test

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func webIssueList(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Oberth-Web-Priority-Defaults", "true")
		next.ServeHTTP(w, r)
	})
}

func TestIssueLiveAgentFilterBeforePaging(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkLiveAgentFilter(t, real) })
	}
}

func checkLiveAgentFilter(t *testing.T, real bool) {
	t.Helper()
	p := issueUpstreamPeople(t, true)
	phase := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Inventory phase", Kind: "milestone", Upstream: "origin"})
	var ids []int64
	for range 2 {
		item := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Inventory review", Upstream: "origin", Milestones: []int64{phase.ID}})
		ids = append(ids, item.ID)
		leaseClaim(t, p, bookingCaller(), apicontract.IssueLockArgs{ID: item.ID, Agent: "original-holder"})
	}
	if !real {
		for _, id := range append([]int64{phase.ID}, ids...) {
			row, err := p.state.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, id)
			if err != nil {
				t.Fatal(err)
			}
			p.f.store.native.SeedIssue(row)
		}
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	_, server, _ := agentBookingPeopleServer(t, p)
	handler := webIssueList(server.Handler())
	for _, id := range ids {
		t.Setenv("OBERTH_ISSUE", strconv.FormatInt(id, 10))
		t.Setenv("OBERTH_AGENT", "first-reviewer")
		peer := startBookingBridge(t, handler, "anthropic", false)
		defer peer.close(t)
	}
	base := "/api/issues?workspace=true&matching_milestones=true&view=in-progress&limit=1&milestone_limit=20&milestone_state=open"
	for _, agent := range []string{"original-holder", "first-reviewer", "REVIEW", "first-reviewer@"} {
		path := base + "&agent=" + agent
		first := issueBookingWire(t, handler, path)
		second := issueBookingWire(t, handler, path+"&before="+strconv.FormatInt(first.NextBefore, 10))
		if first.Total != 2 || first.Counts.Views["in-progress"] != 2 || len(first.Issues) != 1 || first.Issues[0].ID != ids[1] || second.Offset != 1 || len(second.Issues) != 1 || second.Issues[0].ID != ids[0] || second.NextBefore != 0 {
			t.Fatalf("%s page/count mismatch: first=%+v second=%+v", agent, first, second)
		}
		if first.Milestones == nil || len(*first.Milestones) != 1 || (*first.Milestones)[0].Count != 2 {
			t.Fatalf("filtered milestone counts: %+v", first)
		}
	}
	hidden := issueBookingWire(t, handler, base+"&agent=review&upstreams=mirror")
	if hidden.Total != 0 || len(hidden.Issues) != 0 {
		t.Fatal("live booking widened scope", hidden)
	}
	p.f.offset.Add(int64(stateport.AgentLeaseTTL))
	expired := issueBookingWire(t, handler, base+"&agent=review")
	if expired.Total != 0 || expired.Counts.Views["in-progress"] != 0 {
		t.Fatal("expired booking matched", expired)
	}
	holder := issueBookingWire(t, handler, base+"&agent=original-holder")
	if holder.Total != 2 {
		t.Fatal("expiry lost the still-live holder", holder)
	}
}
