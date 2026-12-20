package store

import (
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
	"time"
)

func TestPushRelinksEndedBranchForSecondRound(t *testing.T) {
	for _, mode := range []string{"merged", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			old := claimBatch(v, "first", "lane")
			acceptClaim(t, s, old, fmt.Sprintf("#%d claimed for 60m", v.ID))
			ref := old.Received[0].Ref
			now = now.Add(time.Second)
			if mode == "merged" {
				promotion, pub := prepareClaimLanding(t, s, v.Repo, ref)
				requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
				requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, pub))
				assertIssueDelivery(t, s, stateport.IssueBranch{Repo: v.Repo, Ref: ref, IssueID: v.ID}, "merged")
			} else {
				deleteRelinkBranch(t, s, old, "delete")
			}
			history, err := s.IssueActivity(t.Context(), stateport.IssueActivityQuery{IssueBranch: stateport.IssueBranch{Repo: v.Repo, Ref: ref}, Since: now.Add(-time.Hour), Until: now.Add(time.Hour)})
			requireOK(t, err)
			now = now.Add(time.Second)
			next := claimBatch(v, "second", "second-lane")
			next.Received[0].ObjectSHA = strings.Repeat("c", 40)
			next.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-second", v.ID)
			acceptClaim(t, s, next, fmt.Sprintf("#%d claimed for 60m", v.ID))
			got := relinkIssue(t, s, v.ID)
			if got.Branch != next.Received[0].Ref || got.WorkspaceView(now) != "working" || got.Lock == nil || !got.Lock.Live(now) || got.Title != v.Title {
				t.Fatalf("second round did not become working: %+v", got)
			}
			again, err := s.IssueActivity(t.Context(), stateport.IssueActivityQuery{IssueBranch: stateport.IssueBranch{Repo: v.Repo, Ref: ref}, Since: now.Add(-time.Hour), Until: now.Add(time.Hour)})
			requireOK(t, err)
			if encode(history) != encode(again) {
				t.Fatal("relink changed old branch activity")
			}
			if mode == "merged" {
				assertIssueDelivery(t, s, stateport.IssueBranch{Repo: v.Repo, Ref: ref}, "merged")
			}
			now = now.Add(time.Second)
			assertRelinkSecondLanding(t, s, next, v.ID)
		})
	}
}

func deleteRelinkBranch(t *testing.T, s *Store, b stateport.BatchAcceptance, id string) {
	t.Helper()
	q := b.Received[0]
	q.ReceiveID = id
	q.PreviousSHA = q.ObjectSHA
	q.ObjectSHA = ""
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: id, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}, Deletions: []stateport.BranchDeletion{{Request: q, Publication: model.Publication{ID: id, Repo: q.Repo, Ref: q.Ref, Actor: q.Actor.Identity, PreviousSHA: new(q.PreviousSHA)}}}})
	requireOK(t, err)
}

func TestPushRelinkKeepsLiveForeignClaim(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	v := manualIssue(t, s)
	b := claimBatch(v, "first", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	deleteRelinkBranch(t, s, b, "delete")
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "other"}, stateport.IssueLockRequest{ID: v.ID, Owner: "other", Agent: "other"}))
	before, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if before.Lock == nil || !before.Lock.Live(s.options.Clock()) {
		t.Fatal("fixture did not create a live foreign claim")
	}
	b = claimBatch(v, "second", "lane")
	b.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-next", v.ID)
	acceptClaim(t, s, b, fmt.Sprintf("#%d locked by another agent", v.ID))
	after, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if encode(before) != encode(after) {
		t.Fatal("relink stole foreign claim")
	}
}

func TestPushRefusalReceiptsNameCauseAndCommand(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{{"closed", "closed; oberth issue reopen"}, {"review", "in review; oberth issue update"}, {"waiting", "waiting; oberth issue update"}, {"branch", "branch differs; oberth issue get"}} {
		t.Run(tc.mode, func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			v := manualIssue(t, s)
			b, _ := configureClaimRefusal(t, s, v, tc.mode)
			before, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			_, err = s.AcceptBatch(t.Context(), b)
			requireOK(t, err)
			lines, err := s.ReceiveClaims(t.Context(), b.ReceiveID)
			requireOK(t, err)
			want := tc.want
			if tc.mode == "closed" {
				want = fmt.Sprintf("#%d %s %d", v.ID, want, v.ID)
			}
			if len(lines) != 1 || !strings.HasPrefix(lines[0], want) || !strings.Contains(lines[0], fmt.Sprint(v.ID)) || len(lines[0]) > 80 {
				t.Fatal("receipt cause or next command missing", lines)
			}
			after, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if encode(before) != encode(after) {
				t.Fatal("push cleared authored handoff or changed refused issue")
			}
		})
	}
}

func relinkIssue(t *testing.T, s *Store, id int64) model.Issue {
	t.Helper()
	v, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, id)
	requireOK(t, err)
	delivery, err := s.IssueDelivery(t.Context(), stateport.IssueScope{}, []int64{id})
	requireOK(t, err)
	v.Delivery = delivery[id]
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{Limit: 50})
	requireOK(t, err)
	for _, row := range page.Issues {
		if row.ID == id && row.WorkspaceView(s.options.Clock()) != v.WorkspaceView(s.options.Clock()) {
			t.Fatal("list and detail view disagree", row, v)
		}
	}
	return v
}

func TestPushRelinkPreservesNewWorkOnMergedBranch(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	first := claimBatch(v, "first", "lane")
	acceptClaim(t, s, first, fmt.Sprintf("#%d claimed for 60m", v.ID))
	now = now.Add(time.Second)
	promotion, pub := prepareClaimLanding(t, s, v.Repo, first.Received[0].Ref)
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
	requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, pub))
	now = now.Add(time.Second)
	fresh := claimBatch(v, "fresh-old-branch", "lane")
	fresh.Received[0].ObjectSHA = strings.Repeat("c", 40)
	_, err := s.AcceptBatch(t.Context(), fresh)
	requireOK(t, err)
	before, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	other := claimBatch(v, "other-branch", "lane")
	other.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-other", v.ID)
	_, err = s.AcceptBatch(t.Context(), other)
	requireOK(t, err)
	lines, err := s.ReceiveClaims(t.Context(), other.ReceiveID)
	requireOK(t, err)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "branch differs;") {
		t.Fatal("stole branch with newer unlanded work", lines)
	}
	after, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if encode(before) != encode(after) {
		t.Fatal("changed linked unlanded work")
	}
}

func TestPushRelinkHandoffRequiresAuthoredClear(t *testing.T) {
	for _, status := range []model.IssueWorkStatus{model.IssueReview, model.IssueWaiting} {
		t.Run(string(status), func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			first := claimBatch(v, "first", "lane")
			acceptClaim(t, s, first, fmt.Sprintf("#%d claimed for 60m", v.ID))
			now = now.Add(time.Second)
			promotion, pub := prepareClaimLanding(t, s, v.Repo, first.Received[0].Ref)
			requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
			requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, pub))
			_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "pusher", IssueSession: model.IssueSession{Agent: "lane"}}, model.IssuePatch{ID: v.ID, WorkStatus: &status, WaitingReason: new("Needs review")})
			requireOK(t, err)
			second := claimBatch(v, "second", "lane")
			second.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-next", v.ID)
			_, err = s.AcceptBatch(t.Context(), second)
			requireOK(t, err)
			lines, err := s.ReceiveClaims(t.Context(), second.ReceiveID)
			requireOK(t, err)
			if len(lines) != 1 || !strings.Contains(lines[0], "--work-status ''") {
				t.Fatal("no handoff-clearing command", lines)
			}
			got, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if got.WorkStatus != status || got.Branch != first.Received[0].Ref {
				t.Fatal("push cleared handoff or relinked", got)
			}
			_, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "pusher", IssueSession: model.IssueSession{Agent: "lane"}}, model.IssuePatch{ID: v.ID, WorkStatus: new(model.IssueWorkStatus(""))})
			requireOK(t, err)
			second.ReceiveID = "after-clear"
			second.Received[0].ReceiveID = second.ReceiveID
			acceptClaim(t, s, second, fmt.Sprintf("#%d claimed for 60m", v.ID))
			got = relinkIssue(t, s, v.ID)
			if got.Branch != second.Received[0].Ref || got.WorkspaceView(now) != "working" {
				t.Fatal("clear then push did not relink", got)
			}
		})
	}
}

func TestPushRelinkDoesNotUseForeignDeletion(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	v := manualIssue(t, s)
	first := claimBatch(v, "first", "lane")
	acceptClaim(t, s, first, fmt.Sprintf("#%d claimed for 60m", v.ID))
	_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, "origin/team/other")
	requireOK(t, err)
	foreign := first
	foreign.Repository = "origin/team/other"
	foreign.Received = append([]model.CIRequest(nil), first.Received...)
	foreign.Received[0].Repo = foreign.Repository
	deleteRelinkBranch(t, s, foreign, "foreign-delete")
	second := claimBatch(v, "second", "lane")
	second.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-next", v.ID)
	_, err = s.AcceptBatch(t.Context(), second)
	requireOK(t, err)
	lines, err := s.ReceiveClaims(t.Context(), second.ReceiveID)
	requireOK(t, err)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "branch differs;") {
		t.Fatal("foreign deletion relinked issue", lines)
	}
}

func assertRelinkSecondLanding(t *testing.T, s *Store, next stateport.BatchAcceptance, id int64) {
	t.Helper()
	promotion, pub := prepareClaimLandingNamed(t, s, claimLandingInput{next.Repository, next.Received[0].Ref, "second-landing", strings.Repeat("c", 40)})
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
	requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, pub))
	assertIssueDelivery(t, s, stateport.IssueBranch{Repo: next.Repository, Ref: next.Received[0].Ref}, "merged")
	got := relinkIssue(t, s, id)
	if got.WorkspaceView(s.options.Clock()) != "merged" || got.Lock != nil && got.Lock.Live(s.options.Clock()) {
		t.Fatal("second landing did not end new claim", got)
	}
	acceptClaim(t, s, next, fmt.Sprintf("#%d claimed for 60m", id))
	replay := relinkIssue(t, s, id)
	if encode(got) != encode(replay) {
		t.Fatal("old receive replay revived claim")
	}
}

func TestPushRelinksMergedBranchAfterExplicitReopen(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	first := claimBatch(v, "first", "lane")
	acceptClaim(t, s, first, fmt.Sprintf("#%d claimed for 60m", v.ID))
	now = now.Add(time.Second)
	promotion, pub := prepareClaimLanding(t, s, v.Repo, first.Received[0].Ref)
	requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
	requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, pub))
	current, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	requireOK(t, s.CloseIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: current.Revision}))
	now = now.Add(time.Second)
	closed, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	err = s.ReopenIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: closed.Revision})
	requireOK(t, err)
	second := claimBatch(v, "second", "lane")
	second.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-next", v.ID)
	acceptClaim(t, s, second, fmt.Sprintf("#%d claimed for 60m", v.ID))
	got := relinkIssue(t, s, v.ID)
	if got.Branch != second.Received[0].Ref || got.WorkspaceView(now) != "working" {
		t.Fatal(got)
	}
}
