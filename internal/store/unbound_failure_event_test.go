package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func unboundEventsAfter(t *testing.T, s *Store, after int64) ([]model.AgentEvent, int64) {
	t.Helper()
	page, err := s.Events(t.Context(), stateport.EventFilter{After: after, Limit: 100})
	requireOK(t, err)
	return page.Events, page.NextAfterID
}

func requireUnboundFinished(t *testing.T, events []model.AgentEvent, r stateport.Run) {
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

// The callers in internal/app/start.go pass no event of their own.
func TestUnboundFailureSendsRunFinished(t *testing.T) {
	for _, reason := range []string{stateport.ReasonCreateRefused, stateport.ReasonRetentionRefused, stateport.ReasonRestartAbsent, stateport.ReasonWorkflowOwner} {
		t.Run(reason, func(t *testing.T) {
			s := testStore(t)
			r, _ := accepted(t, s, "unbound")
			_, at := unboundEventsAfter(t, s, 0)
			fail := func() {
				requireOK(t, s.FailUnbound(t.Context(), stateport.Action{Actor: r.Origin.Actor}, stateport.UnboundFailure{RunID: r.ID, Reason: reason}))
			}
			fail()
			events, at := unboundEventsAfter(t, s, at)
			requireUnboundFinished(t, events, r)
			fail()
			if again, _ := unboundEventsAfter(t, s, at); len(again) != 0 {
				t.Fatal("repeating the same failure sent another event", again)
			}
		})
	}
}
