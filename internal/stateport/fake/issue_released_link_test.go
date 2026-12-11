package fake

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueExplicitEarlierReleaseLink(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "unchanged"}[same], func(t *testing.T) { checkFakeEarlierLink(t, same) })
	}
}

func checkFakeEarlierLink(t *testing.T, same bool) {
	t.Helper()

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	repo, ref := "origin/team/repo", "refs/heads/topic"
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: repo, Ref: ref, CommitSHA: new("sha"), CreatedAt: now, Status: stepmodel.RunPassed}})
	f.data.receivedHeads[repo+"\x00refs/heads/topic"] = receivedEvidence{ObjectSHA: "sha"}
	f.data.promotions["p"] = model.Promotion{ID: "p", Repo: repo, SourceRunID: "run", SourceSHA: "sha", SourceRef: ref, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	f.data.publications["land"] = model.Publication{ID: "land", Repo: repo, PromotionID: "p", Ref: "refs/heads/main", ObjectSHA: "result", CommitSHA: new("result"), Status: model.PublicationDelivered}
	f.data.publications["release"] = model.Publication{ID: "release", Repo: repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: "result"}}
	now = now.Add(time.Hour)
	f.data.publications["release-later"] = model.Publication{ID: "release-later", Repo: repo, Status: model.PublicationDelivered, UpdatedAt: now, Release: &model.ReleaseReceipt{Tag: "v2", CommitSHA: "result"}}
	now = now.Add(time.Hour)
	a := stateport.Action{Actor: "worker"}
	v := model.Issue{Title: "earlier release", Kind: model.IssueManual, Upstream: "origin", Repo: repo}
	if same {
		v.Branch = ref
	}
	issue, err := f.CreateIssue(t.Context(), a, v)
	if err != nil {
		t.Fatal(err)
	}
	neighbor, err := f.CreateIssue(t.Context(), a, model.Issue{Title: "unlinked neighbor", Kind: model.IssueManual, Upstream: "origin", Repo: repo, Branch: ref})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := f.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &repo, Branch: &ref})
	if err != nil || linked.State != model.IssueClosed {
		t.Fatal("earlier release link stayed open", linked, err)
	}
	assertFakeLinkedDelivery(t, f, stateport.IssueBranch{IssueID: linked.ID, Repo: repo, Ref: ref}, "released")
	if f.data.issues[neighbor.ID].State != model.IssueOpen {
		t.Fatal("explicit link closed neighboring issue")
	}
	checkFakeEarlierActivity(t, f, linked, now)
	now = now.Add(time.Hour)
	if err := f.ReopenIssue(t.Context(), a, stateport.IssueClose{ID: linked.ID, Revision: linked.Revision}); err != nil {
		t.Fatal(err)
	}
	assertFakeLinkedDelivery(t, f, stateport.IssueBranch{IssueID: linked.ID, Repo: repo, Ref: ref}, "none")
	relinked, err := f.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: &ref})
	if err != nil || relinked.State != model.IssueClosed {
		t.Fatal("explicit relink stayed open", relinked, err)
	}
	changed, err := f.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: new("other")})
	if err != nil {
		t.Fatal(err)
	}
	assertFakeLinkedDelivery(t, f, stateport.IssueBranch{IssueID: changed.ID, Repo: repo, Ref: changed.Branch}, "none")
}

func checkFakeEarlierActivity(t *testing.T, f *Runs, linked model.Issue, now time.Time) {
	t.Helper()
	rows, err := f.IssueActivity(t.Context(), stateport.IssueActivityQuery{All: true, Since: now.Add(-time.Hour), Until: now, Scope: stateport.IssueScope{Global: true}, IssueBranch: stateport.IssueBranch{IssueID: linked.ID}})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, row := range rows {
		if row.Summary == "Released; issue closed" {
			count++
			raw, _ := json.Marshal(row)
			if row.Actor != "system" || !strings.Contains(string(raw), `"release_tag":"v1"`) {
				t.Fatal("closure metadata", row)
			}
		}
	}
	if count != 1 {
		t.Fatal("closure count", count)
	}
}

func assertFakeLinkedDelivery(t *testing.T, f *Runs, b stateport.IssueBranch, want string) {
	t.Helper()
	got, err := f.IssueDelivery(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, []int64{b.IssueID})
	if err != nil || got[b.IssueID] != want {
		t.Fatal("linked delivery", got, err)
	}
}
