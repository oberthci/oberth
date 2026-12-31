package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestIssueOwnerAcrossUplinks(t *testing.T) {
	p := people(t)
	useNoticeStore(t, p.f, p.state)
	m := newLeaseMCP(t, p)
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Assign", Repo: repository, Labels: []string{"a", "b", "c", "d", "e", "f"}})
	m.call("issue_create", map[string]any{"title": "Another", "repo": repository, "body": "second", "owner": "worker"})
	m.call("issue_update", map[string]any{"id": issue.ID, "owner": "owner"})
	m.call("issue_append", map[string]any{"id": issue.ID, "text": "Ready to review"})
	checkOwnerList(t, m, issue.ID)
	for _, own := range []bool{false, true} {
		events := ownerNotices(t, p, adminCaller(), own)
		if len(events) != 2 || events[0].IssueID != issue.ID || events[1].IssueID != issue.ID {
			t.Fatal(events)
		}
		worker := ownerNotices(t, p, workerCaller(), own)
		if len(worker) != 1 || worker[0].IssueID == issue.ID {
			t.Fatal(worker)
		}
	}
	m.call("issue_update", map[string]any{"id": issue.ID, "owner": ""})
	m.call("issue_append", map[string]any{"id": issue.ID, "text": "Unassigned"})
	if got := ownerNotices(t, p, adminCaller(), true); len(got) != 2 {
		t.Fatal(got)
	}
}

func checkOwnerList(t *testing.T, m *leaseMCP, id int64) {
	t.Helper()
	var page apicontract.IssuePage
	raw := m.call("issue_list", map[string]string{"owner": "owner"})
	if err := json.Unmarshal(raw, &page); err != nil || page.Total != 1 || len(page.Issues) != 1 {
		t.Fatal(string(raw), err)
	}
	v := page.Issues[0]
	if v.ID != id || v.Owner != "owner" || len(v.Labels) != 6 || v.Lock != nil {
		t.Fatal(v)
	}
	if page.Counts.Owners["worker"] != 1 || page.Counts.Owners["owner"] != 1 {
		t.Fatal(page.Counts)
	}
}

func ownerNotices(t *testing.T, p *peopleFixture, c apicontract.Caller, own bool) []model.AgentEvent {
	t.Helper()
	q := apicontract.EventsWaitArgs{Kinds: []string{"issue.assigned"}, Snapshot: true, AfterID: new(int64), Own: own}
	if own {
		q.Kinds = nil // The channel lets the server select supported owned events.
	}
	call, err := p.f.s.PrepareEventsWait(t.Context(), c, q)
	out, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return out.Events
}

func TestAssignmentTaskFollowsAgentLabelAndScope(t *testing.T) {
	p := people(t)
	useNoticeStore(t, p.f, p.state)
	registerIssueUpstream(t, p, "other")
	c := workerCaller()
	c.Agent = "lane"
	task, err := p.f.s.CreateTask(t.Context(), c, "events_wait", json.RawMessage(`{"own":true,"kinds":["issue.assigned"],"after_id":0,"limit":1}`))
	if err != nil {
		t.Fatal(err)
	}
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Hidden", Upstream: "other", Owner: "lane"})
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Another lane", Upstream: "origin", Owner: "other-lane"})
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Assigned", Upstream: "origin", Owner: "lane"})
	if err := p.state.Close(); err != nil {
		t.Fatal(err)
	}
	p.state = openLandedStore(t, p.f, p.path)
	p.f.c.People.Issues = p.state
	useNoticeStore(t, p.f, p.state)
	got := observationPayload[apicontract.EventResult](t, readObservation(t, p.f, task.TaskID))
	if len(got.Events) != 1 || got.Events[0].IssueID != issue.ID || got.Events[0].Owner != "lane" || len(got.Events[0].Data) > 0 {
		t.Fatal(got)
	}
	if got := ownerNotices(t, p, workerCaller(), false); len(got) != 0 {
		t.Fatal(got)
	}
	if got := ownerNotices(t, p, c, true); len(got) != 1 || got[0].IssueID != issue.ID {
		t.Fatal(got)
	}
	page, _ := listIssueIDs(t, p, apicontract.IssueListArgs{Owner: "lane"})
	if page.Total != 1 || page.Counts.Owners["lane"] != 1 {
		t.Fatal(page)
	}
}

func TestIssueOwnerEditAndFacet(t *testing.T) {
	for _, real := range []bool{false, true} {
		p := issueUpstreamPeople(t, real)
		if real {
			useNoticeStore(t, p.f, p.state)
		}
		issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "First", Upstream: "origin", Owner: "worker"})
		createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Second", Upstream: "origin", Owner: "worker"})
		createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Third", Upstream: "origin", Owner: "other"})
		page, _ := listIssueIDs(t, p, apicontract.IssueListArgs{Owner: "worker", Limit: 1})
		if page.Total != 2 || len(page.Issues) != 1 || page.Counts.Owners["other"] != 1 || page.Counts.Owners["worker"] != 2 {
			t.Fatal(real, page)
		}
		_, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, Owner: new("bad\nlabel")})
		requireCode(t, err, publicerr.InvalidInput)
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, Title: new("Edited")})
		edited, err := execute(t.Context(), call, err)
		if err != nil || edited.Issue.Owner != "worker" {
			t.Fatal(real, edited, err)
		}
		if got := ownerNotices(t, p, workerCaller(), true); len(got) != 2 {
			t.Fatal(real, got)
		}
	}
}
