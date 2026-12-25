package store

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCloseAttributionWithMovingClock(t *testing.T) {
	opts := testOptions()
	start := opts.Clock()
	var ticks atomic.Int64
	opts.Clock = func() time.Time { return start.Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
	s := testStoreWithOptions(t, opts)
	atomicRepository(t, s)
	issue := manualIssue(t, s)
	for _, name := range []string{"first", "second"} {
		requireOK(t, s.CloseIssue(t.Context(), stateport.Action{Actor: name}, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
		issue = checkMovingCloser(t, s, issue.ID, name)
		requireOK(t, s.ReopenIssue(t.Context(), stateport.Action{Actor: name}, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
		issue = checkMovingCloser(t, s, issue.ID, "")
	}
}

func checkMovingCloser(t *testing.T, s *Store, id int64, want string) model.Issue {
	t.Helper()
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, id)
	requireOK(t, err)
	if got.ClosedBy != want {
		t.Errorf("detail closer=%q, want %q", got.ClosedBy, want)
	}
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	rows := []model.Issue{got}
	rows[0].ClosedBy = ""
	requireOK(t, readPageClosers(t.Context(), tx, rows))
	if rows[0].ClosedBy != want {
		t.Errorf("page closer=%q, want %q", rows[0].ClosedBy, want)
	}
	return got
}
