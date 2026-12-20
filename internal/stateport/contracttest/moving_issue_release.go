package contracttest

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

// Both arrival orders must close only covered manual work and release its claim
// in the same commit as the evidence, audit and activity events.
func checkMovingIssueRelease(t *testing.T, f RunFixture, receiptFirst bool) {
	p := moving(t, f)
	issues := p.(AdministrationPort)
	q, close, closingActor := prepareMovingIssueRelease(t, f, receiptFirst)
	before := movingReleaseSnapshot(t, issues, q)
	poisonMoving(t, f)
	events := movingReleaseEvents(t, p)
	movingFails(t, f, func(a stateport.Action) error { a.Actor = closingActor; return close(a) })
	if !reflect.DeepEqual(before, movingReleaseSnapshot(t, issues, q)) || !reflect.DeepEqual(events, movingReleaseEvents(t, p)) {
		t.Fatal("event failure leaked closure, lease release or events")
	}
	assertMovingReleaseRollback(t, p, receiptFirst)
	mustRun(t, close(stateport.Action{Actor: closingActor}))
	after := movingReleaseSnapshot(t, issues, q)
	assertMovingClosedIssues(t, before, after)
	assertMovingClosedBy(t, issues, closingActor)
	assertMovingReleaseEvents(t, p, closingActor)
	auditCount := len(f.Audit(t))
	if err := close(stateport.Action{Actor: closingActor}); err == nil {
		t.Fatal("stale settlement/promotion replay accepted")
	}
	if !reflect.DeepEqual(after, movingReleaseSnapshot(t, issues, q)) || len(f.Audit(t)) != auditCount {
		t.Fatal("replay changed closed issues or audit")
	}
	assertMovingReleaseEvents(t, p, closingActor)
}

func prepareMovingIssueRelease(t *testing.T, f RunFixture, receiptFirst bool) (stateport.IssueImport, func(stateport.Action) error, string) {
	t.Helper()
	p := moving(t, f)
	issues := p.(AdministrationPort)
	leases := p.(issueLifecyclePort)
	q := movingReleaseIssues()
	_, err := issues.ImportIssues(t.Context(), stateport.Action{Actor: "administrator", Caller: actor.Actor{Identity: "administrator", Admin: true}}, q)
	mustRun(t, err)
	mustRun(t, leases.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, stateport.IssueLockRequest{ID: 50, Owner: "worker"}))
	before := movingReleaseSnapshot(t, issues, q)
	source := acceptOneRun(t, f, RunCase{ID: "release-source", Ref: "refs/heads/topic"})
	mustRun(t, p.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: source.ID, Revision: source.Revision, Status: stepmodel.RunPassed}))
	promotion := movingPromotion(t, f)
	promotion.SourceRunID, promotion.SourceSHA, promotion.SourceRef = source.ID, *source.CommitSHA, source.Ref
	mustRun(t, p.PreparePromotion(t.Context(), stateport.Action{Actor: promotion.Actor}, promotion))
	finish := stateport.PromotionUpdate{ID: promotion.ID, Revision: 1, Status: model.PromotionPassed}
	if !receiptFirst {
		mustRun(t, p.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, finish))
	}
	land := model.Publication{ID: "issue-land", RunID: source.ID, Repo: source.Repo, PromotionID: promotion.ID, Ref: promotion.TargetRef, ObjectSHA: promotion.ResultSHA, CommitSHA: new(promotion.ResultSHA), Actor: "operator", PreviousSHA: new("")}
	startForward(t, p, land)
	mustRun(t, p.SettlePublication(t.Context(), stateport.Action{Actor: land.Actor}, stateport.PublicationResult{ID: land.ID, Attempt: 1, Delivered: true}))
	releaseRun := passedMovingRun(t, f, true)
	release := movingPublication(releaseRun)
	release.ID, release.PreviousSHA = "issue-release", new("")
	mustRun(t, p.PreparePublication(t.Context(), stateport.Action{Actor: release.Actor}, stateport.PublicationIntent{Publication: release}))
	_, err = p.StartPublicationAttempt(t.Context(), stateport.Action{Actor: release.Actor}, stateport.PublicationAttempt{ID: release.ID})
	mustRun(t, err)
	receipt := model.ReleaseReceipt{Tag: releaseRun.Ref, CommitSHA: *releaseRun.CommitSHA, RunID: releaseRun.ID, PublicationID: release.ID}
	settlement := stateport.PublicationResult{ID: release.ID, Attempt: 1, Delivered: true, Release: &receipt}
	if receiptFirst {
		mustRun(t, p.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, settlement))
	}
	if !reflect.DeepEqual(before, movingReleaseSnapshot(t, issues, q)) {
		t.Fatal("incomplete release evidence changed issues")
	}
	closingActor := "publisher"
	close := func(a stateport.Action) error { return p.SettlePublication(t.Context(), a, settlement) }
	if receiptFirst {
		closingActor = "promoter"
		close = func(a stateport.Action) error { return p.FinishPromotion(t.Context(), a, finish) }
	}
	return q, close, closingActor
}

func assertMovingReleaseRollback(t *testing.T, p MovingPort, receiptFirst bool) {
	t.Helper()
	pub, err := p.Publication(t.Context(), "issue-release")
	mustRun(t, err)
	prom, err := p.Promotion(t.Context(), "promotion")
	mustRun(t, err)
	if receiptFirst && (prom.Status != model.PromotionPending || prom.Revision != 1) || !receiptFirst && (pub.Status != model.PublicationPending || pub.Release != nil) {
		t.Fatal("event failure leaked release evidence", pub, prom)
	}
}

func assertMovingClosedIssues(t *testing.T, before, after []model.Issue) {
	t.Helper()
	for i := range before {
		if i >= 2 {
			if !reflect.DeepEqual(before[i], after[i]) {
				t.Fatal("release changed uncovered issue", after[i])
			}
			continue
		}
		if after[i].State != model.IssueClosed || after[i].Revision != before[i].Revision+1 || after[i].ClosedAt == nil || after[i].Lock != nil {
			t.Fatal("covered issue did not close", after[i])
		}
	}
	if after[0].LastWorker == nil || after[0].LastWorker.EndedAt == nil {
		t.Fatal("live claim did not end", after[0])
	}
}

func assertMovingClosedBy(t *testing.T, p AdministrationPort, actor string) {
	t.Helper()
	page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{View: model.IssueViewClosed, Limit: 50})
	mustRun(t, err)
	if len(page.Issues) != 2 {
		t.Fatal("closed list", page.Issues)
	}
	for _, v := range page.Issues {
		if v.ClosedBy != actor {
			t.Fatal("list lost who closed the released issue", v.ID, v.ClosedBy, actor)
		}
	}
}

func movingReleaseIssues() stateport.IssueImport {
	q := stateport.IssueImport{FileSHA256: strings.Repeat("a", 64)}
	at := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := int64(0); i < 4; i++ {
		v := model.IssueImportRecord{ID: 50 + i, Title: "release contract", State: model.IssueOpen, Kind: model.IssueManual, Upstream: "origin", Repo: "origin/team/repo", Branch: "refs/heads/topic", CreatedAt: at, UpdatedAt: at, Occurrences: 1}
		if i == 2 {
			v.Branch = "refs/heads/other"
		}
		if i == 3 {
			v.Repo = "origin/team/other"
		}
		q.Records = append(q.Records, v)
	}
	return q
}

func movingReleaseSnapshot(t *testing.T, p AdministrationPort, q stateport.IssueImport) []model.Issue {
	t.Helper()
	out := make([]model.Issue, len(q.Records))
	for i, v := range q.Records {
		issue, err := p.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, v.ID)
		mustRun(t, err)
		out[i] = issue
	}
	return out
}

func assertMovingReleaseEvents(t *testing.T, p MovingPort, actor string) {
	t.Helper()
	page, err := p.Events(t.Context(), stateport.EventFilter{Limit: 200})
	mustRun(t, err)
	closures, releases := map[int64]int{}, map[int64]int{}
	for _, e := range page.Events {
		if e.Kind == string(model.EventIssueReleased) {
			releases[e.IssueID]++
			rows := stateport.IssueEventActivity(e)
			if len(rows) != 1 || rows[0].Kind != "holder" || rows[0].Summary != "Holder: none" || rows[0].Actor != actor {
				t.Fatal("normal attributed lease release missing", e)
			}
		}
		for _, row := range stateport.IssueEventActivity(e) {
			if row.Summary == "Released; issue closed" {
				closures[e.IssueID]++
				if row.Actor != actor {
					t.Fatal("closing actor", row.Actor, actor)
				}
			}
		}
	}
	if !reflect.DeepEqual(closures, map[int64]int{50: 1, 51: 1}) || !reflect.DeepEqual(releases, map[int64]int{50: 1}) {
		t.Fatal("closure/release event counts", closures, releases)
	}
}

func movingReleaseEvents(t *testing.T, p MovingPort) model.EventPage {
	t.Helper()
	page, err := p.Events(t.Context(), stateport.EventFilter{Limit: 200})
	mustRun(t, err)
	return page
}
