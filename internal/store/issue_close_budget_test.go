package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func nearBudgetIssue(t *testing.T, s *Store, repo string) model.Issue {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	branch := ""
	if repo != "" {
		branch = "topic"
	}
	v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "near limit", Upstream: "origin", Repo: repo, Branch: branch})
	requireOK(t, err)
	prospective := v.Clone()
	prospective.Revision++
	body := strings.Repeat("x", model.IssueBytes-8-len(encode(prospective.Content())))
	v, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: &body})
	requireOK(t, err)
	if n := len(encode(v.Content())); n != model.IssueBytes-8 {
		t.Fatalf("near-budget fixture has %d bytes", n)
	}
	return v
}

func closeNearBudgetIssue(t *testing.T, s *Store, issue model.Issue, operation string) *Store {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	if operation == "manual close" {
		requireOK(t, s.CloseIssue(t.Context(), a, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
		return s
	}
	repo, err := s.Repository(t.Context(), issue.Repo, nil)
	requireOK(t, err)
	reader := s
	run := deliveryRun(t, s, issueDeliveryRun{"budget-release", "sha", stepmodel.RunPassed})
	p := model.Promotion{ID: "budget-promotion", Repo: repo.Canonical, SourceRunID: run.ID, SourceRef: run.Ref, SourceSHA: *run.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "budget-land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	release := model.Publication{ID: "budget-release", Repo: p.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}}
	// Model evidence recorded outside commitMutation on an older installation.
	if operation == "release settle" {
		release.Status, release.Attempts = model.PublicationPending, 1
	}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,status,value) VALUES(?,?,?,?)`, release.ID, repo.ID, release.Status, encode(release))
	requireOK(t, err)
	switch operation {
	case "release settle":
		requireOK(t, s.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: release.ID, Attempt: 1, Delivered: true}))
		stored, err := s.Publication(t.Context(), release.ID)
		requireOK(t, err)
		if stored.Status != model.PublicationDelivered || stored.Release == nil {
			t.Fatal("release receipt was not stored")
		}
	case "later promotion":
		later := model.Promotion{ID: "later", Repo: p.Repo, Revision: 1, SourceRef: "refs/heads/other", TargetRef: p.TargetRef, ResultSHA: "later-result", Status: model.PromotionPending}
		seedIssuePromotion(t, s, later)
		requireOK(t, s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: later.ID, Revision: 1, Status: model.PromotionPassed}))
		stored, err := s.Promotion(t.Context(), later.ID)
		requireOK(t, err)
		if stored.Status != model.PromotionPassed {
			t.Fatal("later promotion was not stored")
		}
	case "startup":
		reader, err = Open(t.Context(), s.path, s.options)
		requireOK(t, err)
		t.Cleanup(func() { requireOK(t, reader.Close()) })
	}
	return reader
}

func TestNearBudgetIssueClosure(t *testing.T) {
	for _, operation := range []string{"release settle", "later promotion", "startup", "manual close"} {
		t.Run(operation, func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock().Add(123456789 * time.Nanosecond)
			s.options.Clock = func() time.Time { return now }
			repo := atomicRepository(t, s)
			issue := nearBudgetIssue(t, s, repo.Canonical)
			a := stateport.Action{Actor: "operator"}
			sibling, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "healthy sibling", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
			requireOK(t, err)
			now = now.Add(time.Second)
			reader := closeNearBudgetIssue(t, s, issue, operation)
			closed, err := reader.Issue(t.Context(), issue.ID)
			requireOK(t, err)
			if closed.State != model.IssueClosed || closed.ClosedAt == nil || !closed.ClosedAt.Equal(now) || closed.Revision != issue.Revision+1 || closed.Body != issue.Body {
				t.Fatal("closure lost state, revision, or content")
			}
			requireCode(t, model.CheckIssueBudget(closed), publicerr.InvalidInput)
			other, err := reader.Issue(t.Context(), sibling.ID)
			requireOK(t, err)
			want := model.IssueClosed
			if operation == "manual close" {
				want = model.IssueOpen
			}
			if other.State != want {
				t.Fatalf("sibling state = %s; want %s", other.State, want)
			}
		})
	}
}

func TestNearBudgetIssueReopen(t *testing.T) {
	s := testStore(t)
	v := nearBudgetIssue(t, s, "")
	// An accepted closed record can grow on reopen because reopened_at is added.
	now := s.options.Clock()
	v.State, v.ClosedAt = model.IssueClosed, &now
	v.Body = ""
	v.Body = strings.Repeat("x", model.IssueBytes-len(encode(v.Content())))
	requireOK(t, model.CheckIssueBudget(v))
	_, err := s.writer.ExecContext(t.Context(), `UPDATE issues SET state=?,value=? WHERE id=?`, v.State, encode(v.Content()), v.ID)
	requireOK(t, err)
	requireOK(t, s.ReopenIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if got.State != model.IssueOpen || got.ClosedAt != nil || got.ReopenedAt == nil || !got.ReopenedAt.Equal(now) || got.Revision != v.Revision+1 || got.Body != v.Body {
		t.Fatal("reopen lost state, revision, or content")
	}
	requireCode(t, model.CheckIssueBudget(got), publicerr.InvalidInput)
}

func TestAuthoredIssueWritesKeepBudget(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		s := testStore(t)
		_, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "too big", Body: strings.Repeat("x", model.IssueBytes)})
		requireCode(t, err, publicerr.InvalidInput)
		var count int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issues`).Scan(&count))
		if count != 0 {
			t.Fatal("oversized create persisted")
		}
	})
	t.Run("update", func(t *testing.T) {
		s := testStore(t)
		v := nearBudgetIssue(t, s, "")
		_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: v.ID, Body: new(v.Body + strings.Repeat("x", 9))})
		requireCode(t, err, publicerr.InvalidInput)
		got, err := s.Issue(t.Context(), v.ID)
		requireOK(t, err)
		if got.Body != v.Body || got.Revision != v.Revision {
			t.Fatal("oversized update persisted")
		}
	})
	t.Run("import", func(t *testing.T) {
		s := testStore(t)
		q := importedBatch()
		q.Records[1].Body = strings.Repeat("x", model.IssueBytes)
		_, err := s.ImportIssues(t.Context(), importAdmin(), q)
		requireCode(t, err, publicerr.InvalidInput)
		if count, audit, seq := issueImportRows(t, s); count != 0 || audit != 0 || seq != 0 {
			t.Fatal("oversized import persisted")
		}
	})
}
