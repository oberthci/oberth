package fake

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func importReleaseFixture(t *testing.T) (*Runs, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	repo := "origin/team/repo"
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: repo, Ref: "refs/heads/topic", CommitSHA: new("sha"), CreatedAt: now, Status: stepmodel.RunPassed}})
	f.data.promotions["p"] = model.Promotion{ID: "p", Repo: repo, SourceRunID: "run", SourceSHA: "sha", SourceRef: "refs/heads/topic", TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	f.data.publications["land"] = model.Publication{ID: "land", Repo: repo, PromotionID: "p", Ref: "refs/heads/main", ObjectSHA: "result", CommitSHA: new("result"), Status: model.PublicationDelivered}
	f.data.publications["release"] = model.Publication{ID: "release", Repo: repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{CommitSHA: "result"}}
	return f, now
}

func TestIssueUpdateReleaseClosesOnlyEditedIssue(t *testing.T) {
	f, now := importReleaseFixture(t)
	f.data.receivedHeads["origin/team/repo\x00refs/heads/topic"] = receivedEvidence{ObjectSHA: "sha"}
	for id := int64(1); id <= 2; id++ {
		v := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: "old work", State: model.IssueOpen, Upstream: "origin", Repo: "origin/team/repo", Branch: "refs/heads/topic", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour), WorkStatus: model.IssueWorkStatus(""), Occurrences: 1}
		if id == 1 {
			v.Branch = ""
		}
		if err := f.data.saveIssue(v); err != nil {
			t.Fatal(err)
		}
	}
	original := f.data.issues[2].Clone()
	got, err := f.UpdateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.IssuePatch{ID: 1, Branch: new("topic")})
	if err != nil || got.State != model.IssueClosed {
		t.Fatal(got, err)
	}
	if f.data.issues[2].State != original.State || f.data.issues[2].Revision != original.Revision {
		t.Fatal("update closed unrelated issue", f.data.issues[2])
	}
	for _, e := range f.data.events {
		if e.IssueID == 2 {
			t.Fatal("update emitted unrelated closure", e)
		}
	}
}

func TestIssueImportReleaseActorMatchesStore(t *testing.T) {
	f, now := importReleaseFixture(t)
	record := model.IssueImportRecord{ID: 50, Title: "imported", State: model.IssueOpen, Kind: model.IssueManual, Upstream: "origin", Repo: "origin/team/repo", Branch: "refs/heads/topic", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour), WorkStatus: model.IssueWorkStatus(""), Occurrences: 1}
	second := record
	second.ID++
	q := stateport.IssueImport{Records: []model.IssueImportRecord{record, second}, FileSHA256: strings.Repeat("a", 64)}
	a := stateport.Action{Actor: "administrator", Caller: actor.Actor{Identity: "administrator", Admin: true}}
	q.DryRun = true
	if _, err := f.ImportIssues(t.Context(), a, q); err != nil {
		t.Fatal(err)
	}
	if len(f.data.issues) != 0 || len(f.data.events) != 0 {
		t.Fatal("dry run leaked state")
	}
	q.DryRun = false
	if _, err := f.ImportIssues(t.Context(), a, q); err != nil {
		t.Fatal(err)
	}
	if f.data.issues[50].State != model.IssueClosed || f.data.issues[51].State != model.IssueClosed {
		t.Fatal("released import stayed open")
	}
	assertFakeImportReleaseActor(t, f)
	count := len(f.data.events)
	replay, err := f.ImportIssues(t.Context(), a, q)
	if err != nil || !replay.AlreadyImported || len(f.data.events) != count {
		t.Fatal("replay repeated closure", replay, err)
	}
}

func assertFakeImportReleaseActor(t *testing.T, f *Runs) {
	t.Helper()
	counts := map[int64]int{}
	for _, e := range f.data.events {
		for _, row := range stateport.IssueEventActivity(e) {
			if row.Summary == "Released; issue closed" {
				counts[e.IssueID]++
				if row.Actor != "system" {
					t.Fatalf("closing actor=%q want system", row.Actor)
				}
			}
		}
	}
	if counts[50] != 1 || counts[51] != 1 || len(counts) != 2 {
		t.Fatal("closure event counts", counts)
	}
}

func TestIssueImportPreservesExistingCoveredIssue(t *testing.T) {
	f, now := importReleaseFixture(t)
	old := model.Issue{ID: 10, Revision: 1, Kind: model.IssueManual, Title: "existing covered issue", State: model.IssueOpen, Upstream: "origin", Repo: "origin/team/repo", Branch: "refs/heads/topic", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour), WorkStatus: model.IssueWorkStatus(""), Occurrences: 1}
	if err := f.data.saveIssue(old); err != nil {
		t.Fatal(err)
	}
	if err := f.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, stateport.IssueLockRequest{ID: old.ID, Owner: "worker"}); err != nil {
		t.Fatal(err)
	}
	before := f.data.issues[old.ID].Clone()
	record := model.IssueImportRecord{ID: 50, Title: "imported", State: model.IssueOpen, Kind: model.IssueManual, Upstream: "origin", Repo: old.Repo, Branch: old.Branch, CreatedAt: old.CreatedAt, UpdatedAt: old.UpdatedAt, WorkStatus: model.IssueWorkStatus(""), Occurrences: 1}
	q := stateport.IssueImport{Records: []model.IssueImportRecord{record}, FileSHA256: strings.Repeat("a", 64)}
	a := stateport.Action{Actor: "administrator", Caller: actor.Actor{Identity: "administrator", Admin: true}}
	if _, err := f.ImportIssues(t.Context(), a, q); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, f.data.issues[old.ID]) {
		t.Fatal("import changed existing claimed issue", f.data.issues[old.ID])
	}
	if f.data.issues[50].State != model.IssueClosed {
		t.Fatal("imported covered issue stayed open")
	}
	for _, e := range f.data.events {
		if e.IssueID == old.ID {
			t.Fatal("import emitted unrelated event", e)
		}
	}
}
