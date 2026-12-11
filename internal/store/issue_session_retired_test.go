package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueSessionRetirementPreservesLeaseEnds(t *testing.T) {
	for _, reclaim := range []bool{false, true} {
		for _, closed := range []bool{false, true} {
			name := "replace"
			if reclaim {
				name = "reclaim"
			}
			if closed {
				name += "-closed"
			} else {
				name += "-idle"
			}
			t.Run(name, func(t *testing.T) { checkIssueSessionRetirement(t, reclaim, closed) })
		}
	}
}

type retiredSessionFixture struct {
	s         *Store
	old       stateport.IssueSessionRecord
	ids       []int64
	unchanged []string
	wantEnd   time.Time
}

func newRetiredSessionFixture(t *testing.T, closed bool) retiredSessionFixture {
	t.Helper()
	s := testStore(t)
	now := s.options.Clock()
	old := stateport.IssueSessionRecord{Ref: "old-generation", Last: now}
	wantEnd := now.Add(model.IssueLeaseDuration)
	if closed {
		wantEnd = now.Add(time.Minute)
		old.Ended = &wantEnd
	}
	requireOK(t, s.SaveIssueSession(t.Context(), "bridge", old, nil))
	f := retiredSessionFixture{s: s, old: old, wantEnd: wantEnd}
	explicitEnd := now.Add(30 * time.Second)
	for i := range 3 {
		issue := manualIssue(t, s)
		f.ids = append(f.ids, issue.ID)
		lock := model.IssueLock{Owner: "holder", Agent: "lane", Host: "node", SessionRef: old.Ref, AcquiredAt: now, ExpiresAt: now.Add(model.IssueLeaseDuration)}
		if i == 1 {
			lock.EndedAt = &explicitEnd
		}
		if i == 2 {
			lock.SessionRef = "live-generation"
		}
		raw := encode(lock)
		f.unchanged = append(f.unchanged, raw)
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,1)`, issue.ID, raw, i == 1)
		requireOK(t, err)
	}
	return f
}

func checkIssueSessionRetirement(t *testing.T, reclaim, closed bool) {
	f := newRetiredSessionFixture(t, closed)
	before := retiredSessionHistory(t, f.s, f.ids[0])
	watch := f.s.Subscribe(stateport.ChangeScope{All: true})
	defer watch.Close()
	next := stateport.IssueSessionRecord{Ref: "live-generation", Last: f.wantEnd.Add(time.Minute)}
	key := "bridge"
	var forgotten []string
	if reclaim {
		key = "new-bridge"
		forgotten = []string{"bridge"}
	}
	f.checkRollback(t, key, next, forgotten)
	requireOK(t, f.s.SaveIssueSession(t.Context(), key, next, forgotten))
	assertHint(t, watch, false)
	f.checkLeases(t)
	if after := retiredSessionHistory(t, f.s, f.ids[0]); before != after {
		t.Fatal("retirement manufactured issue edits or history", before, after)
	}
	records, err := f.s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if len(records) != 1 || records[key].Ref != next.Ref {
		t.Fatal("retired session was retained", records)
	}
}

func (f retiredSessionFixture) checkRollback(t *testing.T, key string, next stateport.IssueSessionRecord, forgotten []string) {
	t.Helper()
	// Fail after lease end retention, proving metadata and session replacement roll back together.
	_, err := f.s.writer.ExecContext(t.Context(), `CREATE TRIGGER reject_session_insert BEFORE INSERT ON issue_sessions BEGIN SELECT RAISE(ABORT,'injected session persistence failure'); END`)
	requireOK(t, err)
	if err = f.s.SaveIssueSession(t.Context(), key, next, forgotten); err == nil {
		t.Fatal("injected persistence failure succeeded")
	}
	var raw string
	requireOK(t, f.s.readers.QueryRowContext(t.Context(), `SELECT value FROM issue_leases WHERE issue_id=?`, f.ids[0]).Scan(&raw))
	if raw != f.unchanged[0] {
		t.Fatal("failed replacement committed retired end", raw)
	}
	records, err := f.s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if len(records) != 1 || records["bridge"].Ref != f.old.Ref {
		t.Fatal("failed replacement changed sessions", records)
	}
	_, err = f.s.writer.ExecContext(t.Context(), `DROP TRIGGER reject_session_insert`)
	requireOK(t, err)
}

func (f retiredSessionFixture) checkLeases(t *testing.T) {
	t.Helper()
	for i, id := range f.ids {
		issue, err := f.s.Issue(t.Context(), id)
		requireOK(t, err)
		lock := issue.Lock
		if lock == nil {
			lock = issue.LastWorker
		}
		if i == 0 && (lock.EndedAt == nil || !lock.EndedAt.Equal(f.wantEnd)) {
			t.Fatal("retired lease lost actual end", lock, f.wantEnd)
		}
		if i > 0 {
			var raw string
			requireOK(t, f.s.readers.QueryRowContext(t.Context(), `SELECT value FROM issue_leases WHERE issue_id=?`, id).Scan(&raw))
			if raw != f.unchanged[i] {
				t.Fatal("retirement changed explicit end or unrelated generation", i, raw)
			}
		}
	}
}

func retiredSessionHistory(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var issue string
	var events, audit int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=?`, id).Scan(&issue))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events`).Scan(&events))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit`).Scan(&audit))
	return encode([]any{issue, events, audit})
}

func TestIssueSessionEndDurablyReleasesMatchingLeases(t *testing.T) {
	f := newRetiredSessionFixture(t, false)
	f.wantEnd = f.old.Last.Add(time.Minute)
	ended := f.old
	ended.Ended, ended.Last = &f.wantEnd, f.wantEnd
	before := retiredSessionHistory(t, f.s, f.ids[0])
	watch := f.s.Subscribe(stateport.ChangeScope{All: true})
	defer watch.Close()
	f.checkRollback(t, "bridge", ended, nil)
	requireOK(t, f.s.SaveIssueSession(t.Context(), "bridge", ended, nil))
	assertHint(t, watch, false)
	f.checkLeases(t)
	if after := retiredSessionHistory(t, f.s, f.ids[0]); after != before {
		t.Fatal("session end authored issue history", before, after)
	}
	records, err := f.s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if got := records["bridge"]; got.Ref != ended.Ref || got.Ended == nil || !got.Ended.Equal(f.wantEnd) {
		t.Fatal("generation end was not durable", got)
	}
}

func TestIssueSessionRetirementUsesObservedIdleEnd(t *testing.T) {
	f := newRetiredSessionFixture(t, false)
	// Traffic advances only memory, so storage still holds the generation start.
	f.wantEnd = f.wantEnd.Add(30 * time.Minute)
	ctx := stateport.WithSessionEnds(t.Context(), leaseSessionEnd{f.wantEnd})
	next := stateport.IssueSessionRecord{Ref: "fresh-generation", Last: f.wantEnd.Add(time.Minute)}
	requireOK(t, f.s.SaveIssueSession(ctx, "bridge", next, nil))
	f.checkLeases(t)
}
