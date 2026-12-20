package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func deletionEventsAfter(t *testing.T, s *Store, after int64) ([]model.AgentEvent, int64) {
	t.Helper()
	page, err := s.Events(t.Context(), stateport.EventFilter{After: after, Limit: 100})
	requireOK(t, err)
	return page.Events, page.NextAfterID
}

func requireDeletionFinished(t *testing.T, events []model.AgentEvent, r stateport.Run) {
	t.Helper()
	found := 0
	for _, e := range events {
		if e.Kind != string(model.EventRunFinished) {
			continue
		}
		found++
		if e.RunID != r.ID || e.Repo != r.Repo || e.Ref != r.Ref {
			t.Fatal("run.finished names another run", e)
		}
	}
	if found != 1 {
		t.Fatalf("%d run.finished events for a run that ended, want 1: %v", found, events)
	}
}

func TestBranchDeletionSendsEndsOfRunAndClaim(t *testing.T) {
	for _, claim := range []string{"live", "expired", "none"} {
		t.Run(claim, func(t *testing.T) { checkBranchDeletionEnds(t, claim) })
	}
}

func checkBranchDeletionEnds(t *testing.T, claim string) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	r, input := accepted(t, s, "deleted")
	v := manualIssue(t, s)
	_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: v.ID, Branch: &input.Request.Ref})
	requireOK(t, err)
	if claim != "none" {
		requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "lane"}, stateport.IssueLockRequest{ID: v.ID, Owner: "lane"}))
	}
	if claim == "expired" {
		now = now.Add(2 * model.IssueLeaseDuration)
	}
	_, at := deletionEventsAfter(t, s, 0)
	request := input.Request
	request.ReceiveID = "branch-delete"
	requireOK(t, recordDeletion(t, s, deletionForTest(request)))
	got, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if got.Status != stepmodel.RunCancelled {
		t.Fatal("the deletion did not cancel the run", got.Status)
	}
	events, at := deletionEventsAfter(t, s, at)
	requireDeletionFinished(t, events, r)
	want := 0
	if claim == "live" {
		want = 1
	}
	if released := countIssueEvents(events, model.EventIssueReleased, v.ID); released != want {
		t.Fatalf("%d issue.released events for a claim that was %s, want %d: %v", released, claim, want, events)
	}
	// A replay of the same deletion changes nothing and tells nothing.
	requireOK(t, recordDeletion(t, s, deletionForTest(request)))
	if again, _ := deletionEventsAfter(t, s, at); len(again) != 0 {
		t.Fatal("the replayed deletion sent events", again)
	}
}

func countIssueEvents(events []model.AgentEvent, kind model.EventKind, issue int64) int {
	found := 0
	for _, e := range events {
		if e.Kind == string(kind) && e.IssueID == issue {
			found++
		}
	}
	return found
}
