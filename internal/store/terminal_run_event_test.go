package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnboundFailureRollsBackWhenGeneratedEventFails(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "unbound")
	before := databaseContents(t, s.readers)
	execute(t, s.writer, `CREATE TRIGGER reject_finished BEFORE INSERT ON events WHEN NEW.kind='run.finished' BEGIN SELECT RAISE(ABORT,'injected event failure'); END`)
	action := stateport.Action{Actor: r.Origin.Actor}
	input := stateport.UnboundFailure{RunID: r.ID, Reason: stateport.ReasonCreateRefused}
	if err := s.FailUnbound(t.Context(), action, input); !hasInjectedCause(err) {
		t.Fatalf("want event insert failure, got %v", err)
	}
	if after := databaseContents(t, s.readers); after != before {
		t.Fatal("failed event insert retained the terminal mutation")
	}
	execute(t, s.writer, `DROP TRIGGER reject_finished`)
	requireOK(t, s.FailUnbound(t.Context(), action, input))
	failed, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	events, _ := unboundEventsAfter(t, s, 0)
	requireUnboundFinished(t, events, r)
	if len(events) != 1 || events[0].Summary != failed.DisplayReason || events[0].ObjectSHA != failed.ObjectSHA ||
		!events[0].At.Equal(*failed.FinishedAt) || failed.Status != stepmodel.RunFailed {
		t.Fatal("generated event disagrees with the committed failure", events, failed)
	}
}

func TestFinishSendsRunFinishedWithoutCallerEvents(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "native")
	action := stateport.Action{Actor: r.Origin.Actor}
	input := stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}
	requireOK(t, s.Finish(t.Context(), action, input))
	requireCode(t, s.Finish(t.Context(), action, input), publicerr.Conflict)
	events, _ := unboundEventsAfter(t, s, 0)
	requireUnboundFinished(t, events, r)
	if len(events) != 1 || events[0].Summary != "run passed" {
		t.Fatal("finished run event lost its verdict", events)
	}
}

func TestRejectedAdmissionSendsRunFinishedWithoutCallerEvents(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	input := rejectedFixture(t, s)
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	_, err = acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	events, _ := unboundEventsAfter(t, s, 0)
	requireUnboundFinished(t, events, r)
	if len(events) != 1 || events[0].Summary != stateport.ReasonAdmission {
		t.Fatal("rejected admission event lost its reason", events)
	}
}
