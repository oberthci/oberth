package store

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueAllActivityScopeAndDelivery(t *testing.T) {
	s := testStore(t)
	r := atomicRepository(t, s)
	now := s.options.Clock().UTC()
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Title: "Work", Kind: model.IssueManual, Upstream: r.Upstream, Repo: r.Canonical, Branch: "refs/heads/topic"})
	requireOK(t, err)
	a := stateport.Action{Actor: "worker", Events: []stateport.EventWrite{{Dedupe: "issue-status", Event: model.AgentEvent{Kind: string(model.EventIssueUpdated), At: now, Summary: "Issue updated"}}}}
	v, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Title: new("renamed")})
	requireOK(t, err)
	p := model.Promotion{ID: "p-history", Repo: r.Canonical, SourceRef: v.Branch, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "land-history", Repo: r.Canonical, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered, UpdatedAt: now.Add(-24 * time.Hour)})
	seedIssuePublication(t, s, model.Publication{ID: "release-history", Repo: r.Canonical, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}, Status: model.PublicationDelivered, UpdatedAt: now})
	requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{{Dedupe: "hidden-history", Event: model.AgentEvent{Kind: string(model.EventIssueUpdated), At: now, IssueID: v.ID, Repo: "private/team/hidden", Upstream: "private", Summary: "hidden note"}}}))
	q := stateport.IssueActivityQuery{All: true, Scope: stateport.IssueScope{Upstreams: []string{r.Canonical}}, IssueBranch: stateport.IssueBranch{IssueID: v.ID}, Since: now.Add(-6 * time.Hour), Until: now.Add(time.Hour)}
	rows, err := s.IssueActivity(t.Context(), q)
	requireOK(t, err)
	kinds := map[string]bool{}
	for i, row := range rows {
		kinds[row.Kind+":"+row.Status] = true
		if strings.Contains(row.Summary, "hidden") {
			t.Fatal("foreign event leaked", row)
		}
		if i > 0 && row.Time.After(rows[i-1].Time) {
			t.Fatal("not newest first", rows)
		}
	}
	for _, key := range []string{"issue:", "delivery:merged", "delivery:released"} {
		if !kinds[key] {
			t.Fatal("missing recorded history", key, rows)
		}
	}
	q.Scope = stateport.IssueScope{Upstreams: []string{"private"}}
	if _, err = s.IssueActivity(t.Context(), q); err == nil {
		t.Fatal("foreign scoped reader received issue events")
	}
}

// The stored issue keeps no closer: a manual close is attributed from its audit row.
func TestManualCloseAttributionReadsTheCloseAudit(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	issue := manualIssue(t, s)
	requireOK(t, s.CloseIssue(t.Context(), stateport.Action{Actor: "closer"}, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
	var stored bool
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT json_type(value,'$.closed_by') IS NOT NULL OR json_type(value,'$.closer') IS NOT NULL FROM issues WHERE id=?`, issue.ID).Scan(&stored))
	if stored {
		t.Fatal("manual close stored its closer in the issue value")
	}
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, issue.ID)
	requireOK(t, err)
	if got.ClosedBy != "closer" {
		t.Fatalf("closed_by = %q, want the closing actor", got.ClosedBy)
	}
}

func TestIssueAllActivityCachedHistoryUpdatesAndSnapshots(t *testing.T) {
	s := testStore(t)
	r := atomicRepository(t, s)
	now := s.options.Clock().UTC()
	p := model.Promotion{ID: "p-history-cache", Repo: r.Canonical, SourceRef: "topic", TargetRef: "main", ResultSHA: "first", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "land-cache", Repo: r.Canonical, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered, Actor: "merger", CreatedAt: now.Add(-time.Hour)})
	read := func() []model.IssueActivity {
		t.Helper()
		rows, err := s.issueDeliveryActivity(t.Context(), r.Canonical, p.SourceRef, 0)
		requireOK(t, err)
		return rows
	}
	rows := read()
	if len(rows) != 1 || rows[0].Actor != "merger" || !rows[0].Time.Equal(now.Add(-time.Hour)) {
		t.Fatal(rows)
	}
	rows[0].Summary = "changed by reader"
	if read()[0].Summary != "Merged to main" {
		t.Fatal("history cache aliases caller's slice")
	}
	old, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = old.Rollback() }()
	_, err = s.snapshotRepositoryEvidence(t.Context(), old, []string{r.Canonical})
	requireOK(t, err)
	seedIssuePromotion(t, s, model.Promotion{ID: "next-cache", Repo: r.Canonical, SourceRef: "other-topic", ResultSHA: "second", BaseSHA: p.ResultSHA, Status: model.PromotionPassed})
	seedIssuePublication(t, s, model.Publication{ID: "release-cache", Repo: r.Canonical, Status: model.PublicationDelivered, Actor: "publisher", UpdatedAt: now, Release: &model.ReleaseReceipt{Tag: "v9", CommitSHA: "second"}})
	rows = read()
	if len(rows) != 2 || rows[0].Status != "released" || rows[0].Actor != "publisher" || rows[0].Summary != "Published release v9" || !rows[0].Time.Equal(now) {
		t.Fatal("audit refresh lost receipt metadata or ancestry", rows)
	}
	historical, err := s.snapshotRepositoryEvidence(t.Context(), old, []string{r.Canonical})
	requireOK(t, err)
	if len(historical.history[r.Canonical][p.SourceRef]) != 1 {
		t.Fatal("old snapshot saw new history", historical.history)
	}
}
