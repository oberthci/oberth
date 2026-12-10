package store

import (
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
	v, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, WorkStatus: new(model.IssueActive)})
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
	for _, key := range []string{"work-status:active", "delivery:landed", "delivery:released"} {
		if !kinds[key] {
			t.Fatal("missing recorded history", key, rows)
		}
	}
	q.Scope = stateport.IssueScope{Upstreams: []string{"private"}}
	if _, err = s.IssueActivity(t.Context(), q); err == nil {
		t.Fatal("foreign scoped reader received issue events")
	}
}
