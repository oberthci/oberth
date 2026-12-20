package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueBatchBeforeUpgrade(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issues := make([]model.Issue, 3)
	for i := range issues {
		var err error
		issues[i], err = s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: fmt.Sprintf("batch item %d", i), Upstream: "origin", Repo: repo.Canonical})
		requireOK(t, err)
	}
	b := claimBatch(issues[0], "batch-claim", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", issues[0].ID))
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"batch-source", "source", stepmodel.RunPassed})
	// The old record has no commit subjects or contained branch heads. Only its
	// source ref can match: a fixing subject and a mention are both invisible.
	p := model.Promotion{ID: "batch-old", Repo: repo.Canonical, SourceRunID: run.ID, SourceSHA: *run.CommitSHA, SourceRef: b.Received[0].Ref, TargetRef: "refs/heads/main", ResultSHA: "batch-result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "batch-land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	for i, v := range issues {
		want := "none"
		if i == 0 {
			want = "merged"
		}
		d, err := s.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{v.ID})
		requireOK(t, err)
		if d[v.ID] != want {
			t.Fatalf("issue %d: %q, want %q", i, d[v.ID], want)
		}
	}
	seedIssuePublication(t, s, model.Publication{ID: "batch-release", Repo: p.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}})
	first, err := s.Issue(t.Context(), issues[0].ID)
	requireOK(t, err)
	if first.State != model.IssueClosed {
		t.Fatal("directly linked release did not close issue")
	}
}

func TestIssueBatchDelivery(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issues := make([]model.Issue, 3)
	for i := range issues {
		var err error
		issues[i], err = s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: fmt.Sprintf("batch item %d", i), Upstream: "origin", Repo: repo.Canonical})
		requireOK(t, err)
	}
	b := claimBatch(issues[0], "claim-batch", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", issues[0].ID))
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"batch-tested", "tested", stepmodel.RunPassed})
	p := model.Promotion{ID: "batch", Repo: repo.Canonical, Actor: b.Actor.Identity, Caller: b.Actor, SourceRunID: run.ID, SourceSHA: *run.CommitSHA, SourceRef: "refs/heads/fix/999-landing", TargetRef: "refs/heads/main", ResultSHA: "result-batch", Commits: map[string]string{
		b.Received[0].ObjectSHA: "refactor: retained claimed work",
		"subject-commit":        fmt.Sprintf("fix: repair parser (#%d)", issues[1].ID),
		*run.CommitSHA:          fmt.Sprintf("fix: repair elsewhere; see #%d", issues[2].ID),
	}}
	requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: p.Actor}, p))
	stored, err := s.Promotion(t.Context(), p.ID)
	requireOK(t, err)
	if fmt.Sprint(stored.IssueIDs) != fmt.Sprint([]int64{issues[0].ID, issues[1].ID}) {
		t.Fatal("wrong batch evidence", stored.IssueIDs)
	}
	checkIssueBatch(t, s, issues, "none")
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: p.Actor}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, RunID: run.ID, Status: model.PromotionPassed}))
	checkIssueBatch(t, s, issues, "none")
	seedIssuePublication(t, s, model.Publication{ID: "batch-landed", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	checkIssueBatch(t, s, issues, "merged")
	seedIssuePublication(t, s, model.Publication{ID: "batch-released", Repo: p.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v2", CommitSHA: p.ResultSHA}})
	checkIssueBatch(t, s, issues, "released")
	updated, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issues[0].ID, Title: new("next part remains in progress")})
	requireOK(t, err)
	if updated.State != model.IssueOpen {
		t.Fatal("partial delivery prevented continued work", updated)
	}
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	d, err := fresh.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{issues[0].ID, issues[1].ID, issues[2].ID})
	requireOK(t, err)
	if d[issues[0].ID] != "released" || d[issues[1].ID] != "released" || d[issues[2].ID] != "none" {
		t.Fatal("restart lost batch evidence", d)
	}
	// Reopening retains the normal floor; old batch evidence cannot resurrect it.
	v, err := s.Issue(t.Context(), issues[1].ID)
	requireOK(t, err)
	requireOK(t, s.CloseIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
	v, err = s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	now = now.Add(time.Second)
	requireOK(t, s.ReopenIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
	d, err = s.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{v.ID})
	requireOK(t, err)
	if d[v.ID] != "none" {
		t.Fatal("old evidence crossed reopen floor", d)
	}
}

func TestIssueBatchAuthorityAndRepository(t *testing.T) {
	for _, mode := range []string{"authorized", "foreign scope", "foreign issue", "restricted unclaimed", "restricted owned", "expired claim"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			repo := atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "repair", Upstream: "origin", Repo: repo.Canonical})
			requireOK(t, err)
			b := claimBatch(issue, "security-claim", "lane")
			who := b.Actor
			want := true
			switch mode {
			case "foreign scope":
				who.Scope = []string{"else"}
				want = false
			case "foreign issue":
				_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET repo='origin/team/other',value=json_set(value,'$.repo','origin/team/other') WHERE id=?`, issue.ID)
				requireOK(t, err)
				want = false
			case "restricted unclaimed":
				who.Scope = append(who.Scope, ":push")
				want = false
			case "restricted owned", "expired claim":
				acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", issue.ID))
				who.Scope = append(who.Scope, ":push")
				if mode == "expired claim" {
					now = now.Add(2 * time.Hour)
					want = false
				}
			}
			p := model.Promotion{ID: "p", Repo: repo.Canonical, Actor: who.Identity, Caller: who, ResultSHA: "result", IssueIDs: []int64{issue.ID}, Commits: map[string]string{"sha": fmt.Sprintf("fix: repair (#%d)", issue.ID)}}
			requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: who.Identity}, p))
			got, err := s.Promotion(t.Context(), p.ID)
			requireOK(t, err)
			if (len(got.IssueIDs) == 1) != want {
				t.Fatal("wrong authority", mode, got.IssueIDs)
			}
		})
	}
}

func checkIssueBatch(t *testing.T, s *Store, issues []model.Issue, want string) {
	t.Helper()
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Repo: issues[0].Repo, State: "open", Limit: 20, Workspace: true})
	requireOK(t, err)
	if len(page.Issues) != 3 {
		t.Fatalf("release closed batch issues: %+v", page)
	}
	for _, v := range page.Issues {
		w := want
		if v.ID == issues[2].ID {
			w = "none"
		}
		if v.Delivery != "" {
			t.Fatalf("issue %d list includes delivery %q", v.ID, v.Delivery)
		}
		d, err := s.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{v.ID})
		requireOK(t, err)
		if d[v.ID] != w {
			t.Fatal("wrong detail delivery", d, v)
		}
		if v.State != model.IssueOpen || v.ClosedAt != nil {
			t.Fatal("delivery closed issue", v)
		}
	}
}

func TestIssueBatchAttributionBound(t *testing.T) {
	for _, size := range []int{10, 11} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := testStore(t)
			repo := atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			commits := map[string]string{}
			var issues []model.Issue
			for i := range size {
				v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: fmt.Sprintf("repair %d", i), Upstream: "origin", Repo: repo.Canonical})
				requireOK(t, err)
				issues = append(issues, v)
				commits[fmt.Sprintf("%040x", i+1)] = fmt.Sprintf("fix: repair (#%d)", v.ID)
			}
			now = now.Add(time.Second)
			got := batchRevertPromotion(t, s, model.Promotion{ID: "batch-bound", Repo: repo.Canonical,
				TargetRef: "refs/heads/main", Commits: commits, MentionedIssueIDs: model.CommitIssueMentions(commits, nil)})
			strict, afterRelease := size, "released"
			if size > 10 {
				strict, afterRelease = 0, "merged"
			}
			if len(got.MentionedIssueIDs) != size || len(got.IssueIDs) != strict {
				t.Fatalf("display matches = %d, strict matches = %d", len(got.MentionedIssueIDs), len(got.IssueIDs))
			}
			for _, v := range issues {
				assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: v.ID, Repo: v.Repo}, "merged")
			}
			batchRevertRelease(t, s, got, "v1")
			for _, v := range issues {
				assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: v.ID, Repo: v.Repo}, afterRelease)
			}
		})
	}
}

func TestIssueUnlinkedDeliveryNeedsAttribution(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "unlinked work", Upstream: "origin", Repo: repo.Canonical})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"unlinked-source", "source", stepmodel.RunPassed})
	p := model.Promotion{ID: "unlinked", Repo: repo.Canonical, SourceRunID: run.ID, SourceSHA: *run.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "unlinked-result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "unlinked-land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: v.ID, Repo: p.Repo}, "none")
}
