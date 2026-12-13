package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBatchRevertReleaseLifecycle(t *testing.T) {
	for _, mode := range []string{"before first release", "after first release", "revert of revert", "other target", "uncertain range"} {
		t.Run(mode, func(t *testing.T) { checkBatchRevertRelease(t, mode) })
	}
}

func checkBatchRevertRelease(t *testing.T, mode string) {
	t.Helper()
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issues := make([]model.Issue, 2)
	for i := range issues {
		var err error
		issues[i], err = s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: fmt.Sprintf("batch repair %d", i), Upstream: "origin", Repo: repo.Canonical})
		requireOK(t, err)
	}
	now = now.Add(time.Second)
	a, b, c, revert := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	p := batchRevertPromotion(t, s, model.Promotion{ID: "first", Repo: repo.Canonical, TargetRef: "refs/heads/main", Commits: map[string]string{
		a: fmt.Sprintf("fix: first part (#%d)", issues[0].ID), b: fmt.Sprintf("fix: second part (#%d)", issues[0].ID), c: fmt.Sprintf("fix: independent repair (#%d)", issues[1].ID),
	}})
	if len(p.IssueCommits[issues[0].ID]) != 2 {
		t.Fatal("attribution did not retain both required commits", p.IssueCommits)
	}
	if mode == "after first release" {
		batchRevertRelease(t, s, p, "v1")
	}
	now = now.Add(time.Second)
	next := model.Promotion{ID: "second", Repo: p.Repo, TargetRef: p.TargetRef, BaseSHA: p.ResultSHA, Commits: map[string]string{revert: "Revert first part\n\nThis reverts commit " + a + "."}}
	if mode == "other target" {
		next.TargetRef = "refs/heads/other"
	}
	if mode == "uncertain range" {
		next.Commits = nil
	}
	p = batchRevertPromotion(t, s, next)
	if mode == "revert of revert" {
		now = now.Add(time.Second)
		p = batchRevertPromotion(t, s, model.Promotion{ID: "third", Repo: p.Repo, TargetRef: p.TargetRef, BaseSHA: p.ResultSHA, Commits: map[string]string{strings.Repeat("e", 40): "Revert revert\n\nThis reverts commit " + revert + "."}})
	}
	// New connections and a cold evidence cache must use only stored attribution.
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	s = fresh
	now = now.Add(time.Second)
	batchRevertRelease(t, s, p, "v2")
	want := "merged"
	if mode == "after first release" || mode == "other target" {
		want = "released"
	}
	assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: issues[0].ID, Repo: p.Repo}, want)
	independent := "released"
	if mode == "uncertain range" {
		independent = "merged"
	}
	assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: issues[1].ID, Repo: p.Repo}, independent)
	assertBatchRevertHistory(t, s, issues[0], mode)
}

func batchRevertPromotion(t *testing.T, s *Store, p model.Promotion) model.Promotion {
	t.Helper()
	run := deliveryRun(t, s, issueDeliveryRun{p.ID + "-run", p.ID + "-source", stepmodel.RunPassed})
	who := claimBatch(model.Issue{}, "", "lane").Actor
	p.Actor, p.Caller = who.Identity, who
	p.SourceRunID, p.SourceSHA, p.SourceRef = run.ID, *run.CommitSHA, "refs/heads/"+p.ID
	p.ResultSHA = p.ID + "-result"
	requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: p.Actor}, p))
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: p.Actor}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}))
	seedIssuePublication(t, s, model.Publication{ID: p.ID + "-land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	stored, err := s.Promotion(t.Context(), p.ID)
	requireOK(t, err)
	return stored
}

func batchRevertRelease(t *testing.T, s *Store, p model.Promotion, tag string) {
	t.Helper()
	seedIssuePublication(t, s, model.Publication{ID: tag, Repo: p.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: tag, CommitSHA: p.ResultSHA}})
}

func TestBatchSameRangeRevertDropsWholeIssue(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "repair", Upstream: "origin", Repo: repo.Canonical})
	requireOK(t, err)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	p := batchRevertPromotion(t, s, model.Promotion{ID: "same-range", Repo: repo.Canonical, TargetRef: "refs/heads/main", Commits: map[string]string{
		a: fmt.Sprintf("fix: first part (#%d)", v.ID), b: fmt.Sprintf("fix: other part (#%d)", v.ID), strings.Repeat("c", 40): "Revert first part\n\nThis reverts commit " + a + ".",
	}})
	if len(p.IssueIDs) != 0 {
		t.Fatal("partially reverted issue was attributed", p.IssueIDs)
	}
	batchRevertRelease(t, s, p, "v1")
	assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: v.ID, Repo: p.Repo}, "none")
}

func TestBatchEvidenceLeavesLegacyPromotionJSONReadable(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "compatible repair", Upstream: "origin", Repo: repo.Canonical})
	requireOK(t, err)
	p := batchRevertPromotion(t, s, model.Promotion{ID: "legacy-read", Repo: repo.Canonical, TargetRef: "refs/heads/main", Commits: map[string]string{strings.Repeat("a", 40): fmt.Sprintf("fix: compatible repair (#%d)", issue.ID), strings.Repeat("c", 40): "Revert repair\n\nThis reverts commit " + strings.Repeat("b", 40) + "."}})
	var body string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM promotions WHERE id=?`, p.ID).Scan(&body))
	// The older readPromotion uses json.Unmarshal, which ignores added JSON keys.
	var legacy struct {
		ID        string                `json:"id"`
		Status    model.PromotionStatus `json:"status"`
		ResultSHA string                `json:"result_sha"`
	}
	requireOK(t, json.Unmarshal([]byte(body), &legacy))
	if legacy.ID != p.ID || legacy.ResultSHA != p.ResultSHA || legacy.Status != model.PromotionPassed {
		t.Fatal("legacy promotion fields changed", legacy)
	}
	var version int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol WHERE singleton=1`).Scan(&version))
	if version != Schema {
		t.Fatal("batch evidence changed schema", version, Schema)
	}
	if len(p.RevertedCommits) != 1 || len(p.IssueCommits[issue.ID]) != 1 {
		t.Fatal("fixture did not persist added evidence", p)
	}
}

func TestBatchOldRecordsKeepExistingReleaseProjection(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "historical repair", Upstream: "origin", Repo: repo.Canonical})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"old-run", "old-sha", stepmodel.RunPassed})
	p := model.Promotion{ID: "old", Repo: repo.Canonical, SourceRunID: run.ID, SourceSHA: *run.CommitSHA, SourceRef: "refs/heads/old", TargetRef: "refs/heads/main", ResultSHA: "old-result", Status: model.PromotionPassed, IssueIDs: []int64{v.ID}}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "old-land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	next := batchRevertPromotion(t, s, model.Promotion{ID: "later", Repo: p.Repo, TargetRef: p.TargetRef, BaseSHA: p.ResultSHA, Commits: map[string]string{"revert": "Revert old work\n\nThis reverts commit " + strings.Repeat("a", 40) + "."}})
	batchRevertRelease(t, s, next, "v1")
	assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: v.ID, Repo: p.Repo}, "released")
}

func assertBatchRevertHistory(t *testing.T, s *Store, issue model.Issue, mode string) {
	t.Helper()
	now := s.options.Clock()
	rows, err := s.IssueActivity(t.Context(), stateport.IssueActivityQuery{IssueBranch: stateport.IssueBranch{IssueID: issue.ID, Repo: issue.Repo}, All: true, Scope: stateport.IssueScope{Global: true}, Since: now.Add(-time.Hour), Until: now.Add(time.Hour)})
	requireOK(t, err)
	merged, releasedBefore := false, false
	for _, row := range rows {
		merged = merged || row.Status == "merged"
		releasedBefore = releasedBefore || row.ReleaseTag == "v1"
		if row.ReleaseTag == "v2" && mode != "other target" {
			t.Fatal("reverted work appeared in new release history", rows)
		}
	}
	if !merged || mode == "after first release" && !releasedBefore {
		t.Fatal("historical delivery fact was lost", rows)
	}
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.State != model.IssueOpen {
		t.Fatal("batch release changed issue closure", got.State)
	}
}
