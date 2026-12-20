package service_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMilestoneFamiliesAcrossUpstreamPages(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			registerIssueUpstream(t, p, "second")
			registerIssueUpstream(t, p, "third")
			want := seedMilestoneFamilies(t, p)
			checkMilestoneFamilyPages(t, issueCursorServer(t, p), want)
		})
	}
}

func seedMilestoneFamilies(t *testing.T, p *peopleFixture) []model.Issue {
	t.Helper()
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Shared root", Kind: "milestone", Due: new("2027-01-15"), Upstream: "global"})
	low := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Small child", Kind: "milestone", Due: new("2027-01-01"), Upstream: "origin", Milestones: []int64{root.ID}})
	other := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Local root", Kind: "milestone", Upstream: "third"})
	high := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Large child", Kind: "milestone", Due: new("2027-02-01"), Upstream: "second", Milestones: []int64{root.ID}})
	child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Local child", Kind: "milestone", Upstream: "third", Milestones: []int64{other.ID}})
	for _, milestone := range []model.Issue{low, high, high, child} {
		createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Fixture work", Upstream: milestone.Upstream, Milestones: []int64{milestone.ID}})
	}
	return []model.Issue{root, high, low, other, child}
}

func checkMilestoneFamilyPages(t *testing.T, server *api.Server, want []model.Issue) {
	t.Helper()
	const path = "/api/issues?workspace=true&upstreams=origin,second,third&milestone_limit=2"
	var first, second, third, previous apicontract.IssuePage
	readListWire(t, server, path, &first)
	assertMilestoneFamilyPage(t, first, 0, want[:2])
	readListWire(t, server, fmt.Sprintf("%s&milestone_before=%d", path, first.MilestoneNextBefore), &second)
	assertMilestoneFamilyPage(t, second, 2, want[2:4])
	readListWire(t, server, fmt.Sprintf("%s&milestone_before=%d", path, second.MilestoneNextBefore), &third)
	assertMilestoneFamilyPage(t, third, 4, want[4:])
	readListWire(t, server, fmt.Sprintf("%s&milestone_after=%d", path, third.MilestoneNextAfter), &previous)
	assertMilestoneFamilyPage(t, previous, 2, want[2:4])
}

func assertMilestoneFamilyPage(t *testing.T, page apicontract.IssuePage, offset int, want []model.Issue) {
	t.Helper()
	if page.Milestones == nil || page.MilestonesOffset == nil || *page.MilestonesOffset != offset ||
		page.MilestonesTotal == nil || *page.MilestonesTotal != 5 || len(*page.Milestones) != len(want) {
		t.Fatalf("unexpected milestone page at %d: %+v", offset, page)
	}
	for i, row := range *page.Milestones {
		var parent []int64
		if row.Parent != nil {
			parent = []int64{*row.Parent}
		}
		if row.ID != want[i].ID || !slices.Equal(parent, want[i].Milestones) {
			t.Fatalf("offset %d row %d: got milestone %d with parent %v, want %d with parent %v", offset, i, row.ID, parent, want[i].ID, want[i].Milestones)
		}
	}
}

func TestIssueWorkTimeMatchesListAndDetail(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			checkIssueWorkTime(t, p, real)
		})
	}
}

type issueWorkReceipt struct {
	id        int64
	view      string
	idleSince *time.Time
	worked    time.Duration
}

func checkIssueWorkTime(t *testing.T, p *peopleFixture, real bool) {
	t.Helper()
	todo := createTask(t, p, "origin", "Unclaimed issue")
	backlog := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Backlog issue", Upstream: "origin", Priority: new("backlog")})
	closed := createTask(t, p, "origin", "Closed issue")
	closeCursorAnchor(t, p, closed.ID, closed.Revision)
	expired := createTask(t, p, "origin", "Expired lease")
	released := createTask(t, p, "origin", "Released lease")
	merged := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Merged fix", Repo: repository})
	live := createTask(t, p, "origin", "Active lease")
	claimTime := p.f.c.Now()
	changeTimingClaim(t, p, expired.ID, false)
	changeTimingClaim(t, p, released.ID, false)
	changeTimingClaim(t, p, merged.ID, false)
	p.f.offset.Add(int64(10 * time.Minute))
	releasedAt := p.f.c.Now()
	changeTimingClaim(t, p, released.ID, true)
	mergedAt := landIssueForTiming(t, p, real, merged)
	p.f.offset.Add(int64(4 * time.Hour))
	changeTimingClaim(t, p, live.ID, false)
	expiresAt := claimTime.Add(model.IssueLeaseDuration)
	want := []issueWorkReceipt{
		{todo.ID, model.IssueViewTodo, nil, 0},
		{backlog.ID, model.IssueViewBacklog, nil, 0},
		{closed.ID, model.IssueViewClosed, nil, 0},
		{live.ID, model.IssueViewInProgress, nil, 0},
		{expired.ID, model.IssueViewIdle, &expiresAt, expiresAt.Sub(claimTime)},
		{released.ID, model.IssueViewIdle, &releasedAt, releasedAt.Sub(claimTime)},
		{merged.ID, model.IssueViewIdle, &mergedAt, mergedAt.Sub(claimTime)},
	}
	server := issueCursorServer(t, p)
	assertIssueWorkTime(t, server, want)
	p.f.offset.Add(int64(10 * time.Minute))
	assertIssueWorkTime(t, server, want)
}

func changeTimingClaim(t *testing.T, p *peopleFixture, id int64, release bool) {
	t.Helper()
	a := stateport.Action{Actor: "fixture-worker"}
	if err := p.f.c.People.Issues.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: id, Owner: a.Actor, Agent: fmt.Sprintf("lane-%d", id), Release: release}); err != nil {
		t.Fatal(err)
	}
}

func landIssueForTiming(t *testing.T, p *peopleFixture, real bool, issue model.Issue) time.Time {
	t.Helper()
	ref := fmt.Sprintf("refs/heads/fix/%d-work", issue.ID)
	a := stateport.Action{Actor: admin().Identity, Caller: admin()}
	_, err := p.f.c.People.Issues.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: &ref})
	requireTimingStep(t, err)
	var moving contracttest.MovingPort = p.f.store.native
	if real {
		moving = p.state
	}
	b := batch(t)
	b.Runs[0].Request.Ref = ref
	b.Runs[0].Prepared = landedAdmission(t, runID, b.Runs[0].Request)
	accepted, err := moving.AcceptBatch(t.Context(), b)
	requireTimingStep(t, err)
	source := accepted.Runs[0]
	requireTimingStep(t, moving.Finish(t.Context(), a, stateport.RunUpdate{ID: source.ID, Revision: source.Revision, Status: stepmodel.RunPassed}))
	return publishTimingMerge(t, p, moving, source)
}

func publishTimingMerge(t *testing.T, p *peopleFixture, moving contracttest.MovingPort, source stateport.Run) time.Time {
	t.Helper()
	a := stateport.Action{Actor: "fixture-promoter", Caller: actor.Actor{Identity: "fixture-promoter"}}
	promotion := model.Promotion{ID: "timing-promotion", Repo: source.Repo, SourceRunID: source.ID, SourceRef: source.Ref, SourceSHA: *source.CommitSHA,
		TargetRef: "refs/heads/main", ResultSHA: "1234567890123456789012345678901234567890", Actor: a.Actor, Caller: a.Caller}
	requireTimingStep(t, moving.PreparePromotion(t.Context(), a, promotion))
	requireTimingStep(t, moving.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: promotion.ID, Revision: 1, Status: model.PromotionPassed}))
	pub := model.Publication{ID: "timing-publication", Repo: source.Repo, Ref: promotion.TargetRef, PromotionID: promotion.ID,
		ObjectSHA: promotion.ResultSHA, CommitSHA: &promotion.ResultSHA, PreviousSHA: new(""), Actor: a.Actor}
	requireTimingStep(t, moving.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: pub}))
	_, err := moving.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: pub.ID})
	requireTimingStep(t, err)
	p.f.offset.Add(int64(5 * time.Minute))
	requireTimingStep(t, moving.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: pub.ID, Delivered: true, Attempt: 1}))
	return p.f.c.Now()
}

func requireTimingStep(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertIssueWorkTime(t *testing.T, server *api.Server, want []issueWorkReceipt) {
	t.Helper()
	var page apicontract.IssuePage
	readListWire(t, server, "/api/issues?state=all", &page)
	for _, expected := range want {
		i := slices.IndexFunc(page.Issues, func(row model.Issue) bool { return row.ID == expected.id })
		if i < 0 {
			t.Fatalf("missing issue %d", expected.id)
		}
		var detail model.Issue
		readListWire(t, server, fmt.Sprintf("/api/issues/%d", expected.id), &detail)
		for _, row := range []model.Issue{page.Issues[i], detail} {
			if row.View != expected.view || !sameIssueIdleTime(row.IdleSince, expected.idleSince) || row.WorkedSeconds != int64(expected.worked/time.Second) {
				t.Errorf("issue %d in %q: idle since %v, worked %ds; want %q, idle since %v, worked %s", row.ID, row.View, row.IdleSince, row.WorkedSeconds, expected.view, expected.idleSince, expected.worked)
			}
		}
	}
}

func sameIssueIdleTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
