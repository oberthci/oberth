package store

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueFiltersAndStalenessAreReadOnly(t *testing.T) {
	t.Parallel()
	options := testOptions()
	at := options.Clock()
	var elapsed atomic.Int64
	options.Clock = func() time.Time { return at.Add(time.Duration(elapsed.Load())) }
	s := testStoreWithOptions(t, options)
	first, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "needle", Body: "detail", Repo: "origin/team/repo", Upstream: "origin"})
	requireOK(t, err)
	_, err = s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "another", Repo: "origin/team/repo", Upstream: "origin"})
	requireOK(t, err)
	page, err := s.Issues(t.Context(), []string{"origin/team/repo"}, model.IssueFilter{Query: "needle", Kind: model.IssueManual, WorkStatus: model.IssueWorkStatus(""), Limit: 1})
	requireOK(t, err)
	if len(page) != 1 || page[0].ID != first.ID {
		t.Fatal("filter ran after pagination")
	}
	elapsed.Store(int64(time.Hour))
	before, err := s.Issue(t.Context(), first.ID)
	requireOK(t, err)
	for range 2 {
		rows, err := s.Issues(t.Context(), []string{"origin/team/repo"}, model.IssueFilter{Limit: 200})
		requireOK(t, err)
		if len(rows) != 2 {
			t.Fatal("staleness boundary was not observed")
		}
	}
	after, err := s.Issue(t.Context(), first.ID)
	requireOK(t, err)
	if encode(before) != encode(after) {
		t.Fatal("read mutated lock, revision or timestamps")
	}
}

func TestProgressRetentionKeepsNewest10000WithoutEvictingTerminal(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	event := model.AgentEvent{Repo: "origin/team/repo", Kind: string(model.EventRunFinished), At: s.options.Clock(), Summary: "run finished"}
	terminalID, err := eventForTest(t.Context(), s, stateport.EventWrite{Event: event, Dedupe: "terminal"})
	requireOK(t, err)
	event.Kind = string(model.EventRunUpdated)
	event.Summary = "run observed"
	result, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<10000)
INSERT INTO events(repo,kind,dedupe,at,value) SELECT ?,?,'progress-'||i,?,? FROM n`, event.Repo, event.Kind, event.At.Format(timestampFormat), encode(event))
	requireOK(t, err)
	inserted, err := result.RowsAffected()
	requireOK(t, err)
	if inserted != 10001 {
		t.Fatal("wrong progress history size", inserted)
	}
	requireOK(t, s.RetainEvents(t.Context(), event.At.Add(-time.Hour), event.At.Add(-time.Hour)))
	var progressCount, terminalCount int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE kind='run.updated'`).Scan(&progressCount))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE id=?`, terminalID).Scan(&terminalCount))
	if progressCount != 10000 || terminalCount != 1 {
		t.Fatal("progress retention consumed wrong partition", progressCount, terminalCount)
	}
}
