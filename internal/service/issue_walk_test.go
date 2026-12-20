package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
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

func TestMilestoneOrderWithUnseenParent(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			registerIssueUpstream(t, p, "hidden")
			seed := func(upstream, due string, parents ...int64) int64 {
				return createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Fixture milestone", Kind: "milestone", Due: &due, Upstream: upstream, Milestones: parents}).ID
			}
			unseen := seed("global", "2027-01-01")
			late := seed("origin", "2027-03-01", unseen)
			seed("hidden", "2027-01-05", unseen)
			early := seed("origin", "2027-02-01", unseen)
			root := seed("origin", "2027-02-15")
			child := seed("origin", "2027-01-01", root)
			who := workerCaller()
			who.CredentialID = "test-credential"
			var page apicontract.IssuePage
			readListWire(t, serviceHTTPServer(t, p.f, apifake.NewAuth(who)), "/api/issues?workspace=true", &page)
			ids := []int64{}
			for _, row := range *page.Milestones {
				ids = append(ids, row.ID)
			}
			if want := []int64{early, root, child, late}; *page.MilestonesTotal != len(want) || !slices.Equal(ids, want) {
				t.Fatalf("milestones %v of %d, want %v", ids, *page.MilestonesTotal, want)
			}
		})
	}
}

func seedMilestoneFamilies(t *testing.T, p *peopleFixture) []model.Issue {
	t.Helper()
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Shared root", Kind: "milestone", Due: new("2027-01-15"), Upstream: "global"})
	high := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Large child", Kind: "milestone", Due: new("2027-02-01"), Upstream: "second", Milestones: []int64{root.ID}})
	low := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Small child", Kind: "milestone", Due: new("2027-01-01"), Upstream: "origin", Milestones: []int64{root.ID}})
	other := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Local root", Kind: "milestone", Upstream: "third"})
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
	high := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Urgent released lease", Upstream: "origin", Priority: new("high")})
	merged := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Merged fix", Repo: repository})
	live := createTask(t, p, "origin", "Active lease")
	claimTime := p.f.c.Now()
	changeTimingClaim(t, p, expired.ID, false)
	changeTimingClaim(t, p, released.ID, false)
	changeTimingClaim(t, p, high.ID, false)
	changeTimingClaim(t, p, merged.ID, false)
	p.f.offset.Add(int64(10 * time.Minute))
	releasedAt := p.f.c.Now()
	changeTimingClaim(t, p, released.ID, true)
	changeTimingClaim(t, p, high.ID, true)
	mergedAt := landIssueForTiming(t, p, real, merged)
	p.f.offset.Add(int64(4 * time.Hour))
	changeTimingClaim(t, p, live.ID, false)
	_, err := p.f.c.People.Issues.UpdateIssue(t.Context(), stateport.Action{Actor: admin().Identity, Caller: admin()},
		model.IssuePatch{ID: released.ID, Title: new("Edited after release")})
	requireTimingStep(t, err)
	expiresAt := claimTime.Add(model.IssueLeaseDuration)
	want := []issueWorkReceipt{
		{todo.ID, model.IssueViewTodo, nil, 0},
		{backlog.ID, model.IssueViewBacklog, nil, 0},
		{closed.ID, model.IssueViewClosed, nil, 0},
		{live.ID, model.IssueViewInProgress, nil, 0},
		{expired.ID, model.IssueViewIdle, &expiresAt, expiresAt.Sub(claimTime)},
		{released.ID, model.IssueViewIdle, &releasedAt, releasedAt.Sub(claimTime)},
		{high.ID, model.IssueViewIdle, &releasedAt, releasedAt.Sub(claimTime)},
		{merged.ID, model.IssueViewIdle, &mergedAt, mergedAt.Sub(claimTime)},
	}
	server := issueCursorServer(t, p)
	assertIssueWorkTime(t, server, want)
	assertIdleCursorTime(t, server, []int64{high.ID, expired.ID, merged.ID, released.ID})
	p.f.offset.Add(int64(10 * time.Minute))
	assertIssueWorkTime(t, server, want)
}

func assertIdleCursorTime(t *testing.T, server *api.Server, want []int64) {
	t.Helper()
	const path = "/api/issues?view=idle&limit=2"
	var first, second, previous apicontract.IssuePage
	readListWire(t, server, path, &first)
	assertIdlePage(t, first, 0, want[:2])
	readListWire(t, server, fmt.Sprintf("%s&before=%d", path, first.NextBefore), &second)
	assertIdlePage(t, second, 2, want[2:])
	readListWire(t, server, fmt.Sprintf("%s&after=%d", path, second.NextAfter), &previous)
	assertIdlePage(t, previous, 0, want[:2])
}

func assertIdlePage(t *testing.T, page apicontract.IssuePage, offset int, want []int64) {
	t.Helper()
	ids := make([]int64, 0, len(page.Issues))
	for _, row := range page.Issues {
		ids = append(ids, row.ID)
	}
	if page.Offset != offset || page.Total != 4 || !slices.Equal(ids, want) {
		t.Fatalf("idle page offset %d total %d rows %v, want offset %d rows %v", page.Offset, page.Total, ids, offset, want)
	}
}

func TestClosedPriorityFacetsUseSelectedScope(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			registerIssueUpstream(t, p, "second")
			seed := func(upstream, priority, label string, closeRow bool) int64 {
				row := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Priority fixture", Upstream: upstream, Priority: &priority, Labels: []string{label}})
				if closeRow {
					closeCursorAnchor(t, p, row.ID, row.Revision)
				}
				return row.ID
			}
			high := seed("origin", "high", "verified", true)
			seed("origin", "medium", "verified", true)
			seed("origin", "low", "other", true)
			seed("origin", "high", "verified", false)
			seed("second", "high", "verified", true)
			checkClosedPriorityFacets(t, issueCursorServer(t, p), high)
		})
	}
}

func checkClosedPriorityFacets(t *testing.T, server *api.Server, high int64) {
	t.Helper()
	const path = "/api/issues?view=closed&workspace=true&upstreams=origin&label=verified&limit=1"
	var page apicontract.IssuePage
	readListWire(t, server, path+"&priority=high", &page)
	if page.Total != 1 || len(page.Issues) != 1 || page.Issues[0].ID != high {
		t.Fatalf("closed priority did not select the high row: %d rows, total %d", len(page.Issues), page.Total)
	}
	for _, q := range []apicontract.IssuePage{page, mcpIssueCursorPage(t, server, `{"view":"closed","upstreams":["origin"],"label":["verified"],"priority":"none","limit":1}`)} {
		if q.Counts.Priorities["high"] != 1 || q.Counts.Priorities["medium"] != 1 || q.Counts.Priorities["low"] != 0 {
			t.Fatalf("wrong closed priority counts: %v", q.Counts.Priorities)
		}
	}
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
		for _, row := range []model.Issue{page.Issues[i], detail, mcpIssueFromMany(t, server, expected.id)} {
			if row.View != expected.view || !sameIssueIdleTime(row.IdleSince, expected.idleSince) || row.WorkedSeconds != int64(expected.worked/time.Second) {
				t.Errorf("issue %d in %q: idle since %v, worked %ds; want %q, idle since %v, worked %s", row.ID, row.View, row.IdleSince, row.WorkedSeconds, expected.view, expected.idleSince, expected.worked)
			}
		}
	}
}

func mcpIssueFromMany(t *testing.T, server *api.Server, id int64) model.Issue {
	t.Helper()
	raw := scopeMCPBody(t, scopedMCPRequest(server, "issue_get_many", fmt.Sprintf(`{"ids":[%d]}`, id)))
	var many apicontract.IssueManyResult
	if err := json.Unmarshal([]byte(raw), &many); err != nil || len(many.Issues) != 1 || many.Issues[0].Issue == nil {
		t.Fatal(err, raw)
	}
	return *many.Issues[0].Issue
}

func sameIssueIdleTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func TestLandingKeepsEarlierLeaseEnd(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Late landing", Repo: repository})
			expiresAt := p.f.c.Now().Add(model.IssueLeaseDuration)
			changeTimingClaim(t, p, issue.ID, false)
			p.f.offset.Add(int64(5 * time.Hour))
			landIssueForTiming(t, p, real, issue)
			assertIssueWorkTime(t, issueCursorServer(t, p), []issueWorkReceipt{{issue.ID, model.IssueViewIdle, &expiresAt, model.IssueLeaseDuration}})
		})
	}
}

func TestMergedClaimIsNotUnrenewed(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Merged fix", Repo: repository})
			changeTimingClaim(t, p, issue.ID, false)
			p.f.offset.Add(int64(10 * time.Minute))
			landIssueForTiming(t, p, real, issue)
			p.f.offset.Add(int64(time.Minute))
			var stats interface {
				AssistStats(context.Context, stateport.AssistStatsFilter) (model.AssistStats, error)
			} = p.f.store.native
			if real {
				stats = p.state
			}
			now := p.f.c.Now()
			got, err := stats.AssistStats(t.Context(), stateport.AssistStatsFilter{Repositories: []string{repository}, Since: now.Add(-time.Hour), Until: now})
			requireTimingStep(t, err)
			if got.Claims == nil || got.Claims.EndedUnrenewed24h != 0 || got.Claims.LiveBySource["explicit"] != 0 {
				t.Fatalf("merged claim counts in the claim totals: %+v", got.Claims)
			}
		})
	}
}

func TestLandingKeepsEarlierSessionEnd(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Fix after a lost connection", Repo: repository})
			a := stateport.Action{Actor: "fixture-worker"}
			requireTimingStep(t, p.f.c.People.Issues.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor, Agent: "lane", SessionRef: "lease-session"}))
			p.f.offset.Add(int64(10 * time.Minute))
			sessionEnd := p.f.c.Now()
			landIssueForTiming(t, p, real, issue)
			ctx := stateport.WithSessionEnds(t.Context(), fixedLeaseEnd{sessionEnd})
			got, err := p.f.c.People.Issues.ScopedIssue(ctx, stateport.IssueScope{Upstreams: []string{"origin"}}, issue.ID)
			requireTimingStep(t, err)
			if got.Lock == nil || got.Lock.EndedAt == nil || !got.Lock.EndedAt.Equal(sessionEnd) {
				t.Fatalf("claim %+v, want end %s", got.Lock, sessionEnd)
			}
		})
	}
}

func TestBacklogPriorityFacetsCountOpenIssues(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			for _, priority := range []string{"high", "low", "backlog"} {
				createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Priority fixture", Upstream: "origin", Priority: &priority})
			}
			var page apicontract.IssuePage
			readListWire(t, issueCursorServer(t, p), "/api/issues?view=backlog", &page)
			if page.Total != 1 || page.Counts.Priorities["high"] != 1 || page.Counts.Priorities["low"] != 1 {
				t.Fatalf("backlog of %d rows has priority counts %v", page.Total, page.Counts.Priorities)
			}
		})
	}
}
