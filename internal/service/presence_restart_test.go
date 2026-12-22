package service_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func presenceHTTPPage(t *testing.T, m *leaseMCP) apicontract.IssuePage {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/issues?view=in-progress&workspace=true", nil)
	req.Header.Set("Authorization", "Bearer valid")
	res := httptest.NewRecorder()
	m.server.Handler().ServeHTTP(res, req)
	var page apicontract.IssuePage
	if res.Code != 200 {
		t.Fatalf("HTTP read status=%d", res.Code)
	}
	if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func renewedPresenceBridge(t *testing.T) (*leaseMCP, model.Issue) {
	t.Helper()
	p := people(t)
	m := newLeaseMCP(t, p)
	issue := createTask(t, p, "origin", "recently renewed work")
	m.claim(issue.ID)
	m.call("issue_update", apicontract.IssueUpdateArgs{ID: issue.ID, Agent: "lane", Host: "node"})
	p.f.offset.Add(int64(40 * time.Minute))
	m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	p.f.offset.Add(int64(40 * time.Minute))
	m.call("issue_lock", apicontract.IssueLockArgs{ID: issue.ID, Agent: "lane", Host: "node", Repos: []string{repository}})
	p.f.offset.Add(int64(time.Minute))
	assertPresenceWorking(t, m, 1)
	return m, issue
}

func assertPresenceWorking(t *testing.T, m *leaseMCP, want int) {
	t.Helper()
	page := presenceHTTPPage(t, m)
	if page.Agents == nil || page.Agents.Count != want || page.Counts.Views[model.IssueViewInProgress] != want || len(page.Issues) != want {
		t.Fatalf("working claim count: agents=%+v working=%d rows=%d want=%d", page.Agents, page.Counts.Views[model.IssueViewInProgress], len(page.Issues), want)
	}
}

func restartPresenceBridge(m *leaseMCP) *leaseMCP {
	m.t.Helper()
	// Drain stops observers; it neither sends EOF nor flushes in-memory Last.
	m.server.BeginDrain()
	return newLeaseMCP(m.t, m.p)
}

func TestPresenceRecentClaimSurvivesLongGenerationRestart(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"reader", "reconnect", "EOF"} {
		t.Run(first, func(t *testing.T) {
			t.Parallel()
			checkRenewedPresenceRestart(t, first)
		})
	}
}

func checkRenewedPresenceRestart(t *testing.T, first string) {
	m, issue := renewedPresenceBridge(t)
	wantEnd := m.p.f.c.Now()
	m = restartPresenceBridge(m)
	if first == "EOF" {
		m.call(apicontract.SessionEndMethod, nil)
		assertDurablePresenceEnd(t, m, issue.ID, wantEnd)
		m = restartPresenceBridge(m)
		assertPresenceWorking(t, m, 0)
		return
	}
	if first == "reconnect" {
		m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	}
	assertPresenceWorking(t, m, 1)
	m.p.f.offset.Add(int64(59*time.Minute - time.Nanosecond))
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 1)
	m.p.f.offset.Add(int64(time.Nanosecond))
	assertPresenceWorking(t, m, 0)
}

func assertDurablePresenceEnd(t *testing.T, m *leaseMCP, id int64, want time.Time) {
	t.Helper()
	issue, err := m.p.state.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, id)
	if err != nil {
		t.Fatal(err)
	}
	lock := issue.Lock
	if lock == nil {
		lock = issue.LastWorker
	}
	if lock == nil || lock.EndedAt == nil || !lock.EndedAt.Equal(want) {
		t.Fatalf("durable generation end: lock=%+v want=%v", lock, want)
	}
}

func TestPresenceRestartDoesNotExtendAbsentAgent(t *testing.T) {
	p := people(t)
	m := newLeaseMCP(t, p)
	issue := createTask(t, p, "origin", "bounded absent claimant")
	m.claim(issue.ID)
	for range 2 {
		p.f.offset.Add(int64(20 * time.Minute))
		m = restartPresenceBridge(m)
		assertPresenceWorking(t, m, 1)
	}
	p.f.offset.Add(int64(model.IssueLeaseDuration - 40*time.Minute))
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 0)
}

func TestPresenceRestartReadOnlyRunUsesDurableIdleBound(t *testing.T) {
	m, issue := renewedPresenceBridge(t)
	seedPresenceRun(t, m.p, issue.ID)
	m.p.f.offset.Add(int64(39 * time.Minute))
	m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	m.p.f.offset.Add(int64(40 * time.Minute))
	// Read-only traffic keeps the live server's generation and run-backed claim live.
	m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	assertPresenceWorking(t, m, 1)
	// A checkpoint keeps accepted read activity across restart, including its
	// at-most-one-minute coalescing window. A live run alone never extends it.
	wantEnd := m.p.f.c.Now().Add(time.Hour + time.Minute)
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 1)
	var got model.Issue
	if err := json.Unmarshal(m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID}), &got); err != nil {
		t.Fatal(err)
	}
	if got.Lock == nil || !got.Lock.Live(m.p.f.c.Now()) || !got.Lock.RunLive {
		t.Fatal("restart ended active run-backed claim", got)
	}
	// With no further calls, even repeated restarts cannot move the deadline.
	m.p.f.offset.Add(int64(time.Hour + time.Minute - time.Nanosecond))
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 1)
	m.p.f.offset.Add(int64(time.Nanosecond))
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 0)
	m.call(apicontract.SessionEndMethod, nil)
	assertDurablePresenceEnd(t, m, issue.ID, wantEnd)
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 0)
}

func seedPresenceRun(t *testing.T, p *peopleFixture, issue int64) {
	t.Helper()
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	summary, err := json.Marshal(map[string]any{"created_at": p.f.c.Now()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending)
 SELECT 'presence-run',id,?,'running',0,'{"actor":"worker","trigger":"branch"}',?,0,1,0 FROM repositories WHERE canonical=?`, fmt.Sprintf("refs/heads/fix/%d-work", issue), string(summary), repository)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPresenceRecoveredRetirementKeepsStaleWindow(t *testing.T) {
	m, issue := renewedPresenceBridge(t)
	m = restartPresenceBridge(m)
	wantEnd := m.p.f.c.Now().Add(time.Hour)
	m.p.f.offset.Add(int64(time.Hour))
	fresh := createTask(t, m.p, "origin", "new generation")
	m.claim(fresh.ID)
	assertDurablePresenceEnd(t, m, issue.ID, wantEnd)
	m = restartPresenceBridge(m)
	m.checkRetiredWindow(issue.ID, wantEnd, false)
	m.p.f.offset.Add(int64(2 * time.Hour))
	m.checkRetiredWindow(issue.ID, wantEnd, false)
	m.p.f.offset.Add(int64(time.Nanosecond))
	m.checkRetiredWindow(issue.ID, wantEnd, true)
}

func TestPresenceEndedGenerationNeverRevives(t *testing.T) {
	m, issue := renewedPresenceBridge(t)
	wantEnd := m.p.f.c.Now()
	m.call(apicontract.SessionEndMethod, nil)
	m = restartPresenceBridge(m)
	assertPresenceWorking(t, m, 0)
	m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID})
	assertPresenceWorking(t, m, 0)
	assertDurablePresenceEnd(t, m, issue.ID, wantEnd)
}

func TestPresenceRestartRecoversDifferentClaimLabels(t *testing.T) {
	for _, labels := range []model.IssueSession{{Agent: "explicit-lane", Host: "explicit-node"}, {}} {
		t.Run(labels.Agent+"/"+labels.Host, func(t *testing.T) {
			p := people(t)
			m := newLeaseMCP(t, p)
			issue := createTask(t, p, "origin", "claim labels independent of transport labels")
			args := apicontract.IssueLockArgs{ID: issue.ID, Agent: labels.Agent, Host: labels.Host}
			m.call("issue_lock", args)
			p.f.offset.Add(int64(40 * time.Minute))
			m.call("issue_get", apicontract.IssueGetArgs{ID: issue.ID})
			p.f.offset.Add(int64(40 * time.Minute))
			m.call("issue_lock", args)
			p.f.offset.Add(int64(time.Minute))
			assertPresenceWorking(t, m, 1)
			m = restartPresenceBridge(m)
			assertPresenceWorking(t, m, 1)
			wantEnd := p.f.c.Now()
			m.call(apicontract.SessionEndMethod, nil)
			assertDurablePresenceEnd(t, m, issue.ID, wantEnd)
		})
	}
}
