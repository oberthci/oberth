package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"testing"
	"time"
)

func TestReviewIdleResumePreservesStaleWindow(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)
	p.f.offset.Add(int64(3 * time.Hour))
	first := createTask(t, p, "origin", "initial active work")
	m.claim(first.ID)
	m.call("issue_update", apicontract.IssueUpdateArgs{ID: first.ID, Agent: "lane", Host: "node", WorkStatus: new("active")})
	wantEnd := p.f.c.Now().Add(model.IssueLeaseDuration)
	p.f.offset.Add(int64(model.IssueLeaseDuration + time.Minute))
	fresh := createTask(t, p, "origin", "fresh work")
	m.claim(fresh.ID)
	var old model.Issue
	if err := json.Unmarshal(m.call("issue_get", apicontract.IssueGetArgs{ID: first.ID}), &old); err != nil {
		t.Fatal(err)
	}
	if old.Lock != nil || old.LastWorker == nil {
		t.Fatal("ended-work setup failed")
	}
	if old.Stale || old.LastWorker.EndedAt == nil || !old.LastWorker.EndedAt.Equal(wantEnd) {
		t.Fatalf("one minute after idle end: stale=%v ended=%v want_end=%v acquired=%v", old.Stale, old.LastWorker.EndedAt, wantEnd, old.LastWorker.AcquiredAt)
	}
}

func TestRetiredBridgeStaleWindowSurvivesRestart(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(map[bool]string{false: "idle", true: "closed"}[closed], func(t *testing.T) { checkRetiredBridgeRestart(t, closed) })
	}
}

func checkRetiredBridgeRestart(t *testing.T, closed bool) {
	p := people(t)
	m := newLeaseMCP(t, p)
	p.f.offset.Add(int64(3 * time.Hour))
	first := createTask(t, p, "origin", "active work before retirement")
	m.claim(first.ID)
	m.call("issue_update", apicontract.IssueUpdateArgs{ID: first.ID, Agent: "lane", Host: "node", WorkStatus: new("active")})
	wantEnd := p.f.c.Now().Add(model.IssueLeaseDuration)
	if closed {
		p.f.offset.Add(int64(time.Minute))
		m.call(apicontract.SessionEndMethod, nil)
		wantEnd = p.f.c.Now()
	} else {
		p.f.offset.Add(int64(model.IssueLeaseDuration))
	}
	p.f.offset.Add(int64(time.Minute))
	fresh := createTask(t, p, "origin", "fresh generation")
	m.claim(fresh.ID)
	m.server.BeginDrain()
	m = newLeaseMCP(t, p)
	m.checkRetiredWindow(first.ID, wantEnd, false)
	p.f.offset.Add(int64(wantEnd.Add(2 * time.Hour).Sub(p.f.c.Now())))
	m.checkRetiredWindow(first.ID, wantEnd, false)
	p.f.offset.Add(int64(time.Nanosecond))
	m.checkRetiredWindow(first.ID, wantEnd, true)
}

func (m *leaseMCP) checkRetiredWindow(id int64, wantEnd time.Time, wantStale bool) {
	m.t.Helper()
	var old model.Issue
	if err := json.Unmarshal(m.call("issue_get", apicontract.IssueGetArgs{ID: id}), &old); err != nil {
		m.t.Fatal(err)
	}
	if old.Lock != nil || old.LastWorker == nil || old.LastWorker.EndedAt == nil || !old.LastWorker.EndedAt.Equal(wantEnd) || old.Stale != wantStale {
		m.t.Fatalf("retired end/stale changed after restart: %+v last=%+v wantEnd=%v wantStale=%v", old, old.LastWorker, wantEnd, wantStale)
	}
	var page apicontract.IssuePage
	if err := json.Unmarshal(m.call("issue_list", apicontract.IssueListArgs{Stale: true}), &page); err != nil {
		m.t.Fatal(err)
	}
	found := false
	for _, issue := range page.Issues {
		if issue.ID == id {
			found = true
		}
	}
	if found != wantStale {
		m.t.Fatal("list and get disagree on retired stale window", found, wantStale)
	}
}
