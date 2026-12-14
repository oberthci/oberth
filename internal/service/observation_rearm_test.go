package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A hold that was delivered while usable and is then blocked for a passing
// reason, with an agent that waits in a chain of 60 s deadlines.
func TestTaskBlockedHoldDoesNotRepeatAtSuccessiveDeadlines(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	first := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(first.HeldNotices) != 1 || first.TimedOut {
		t.Fatal("initial hold was not delivered", first)
	}
	blocked := h
	blocked.Actionable, blocked.Reason = false, "run is still finishing"
	f.holds.setLive(runID, []model.LiveHold{blocked})
	offset := time.Duration(0)
	for cycle := 1; cycle <= 4; cycle++ {
		task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID, TimeoutS: 60})
		before := readObservation(t, f, task.TaskID).Status
		offset += 60 * time.Second
		f.offset.Store(int64(offset))
		got := readObservation(t, f, task.TaskID)
		out := observationPayload[apicontract.WaitResult](t, got)
		if before != "working" || got.Status != "completed" || len(out.HeldNotices) != 0 || !out.TimedOut || out.SnapshotNeeded {
			t.Errorf("wait %d repeated a blocked delivery: before=%s status=%s result=%+v", cycle, before, got.Status, out)
		}
	}
}

// The same hold, blocked until the run ends.
func TestTaskBlockedHoldDoesNotRepeatAtRunEnd(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
	blocked := h
	blocked.Actionable, blocked.Reason = false, "run is still finishing"
	f.holds.setLive(runID, []model.LiveHold{blocked})
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	before := readObservation(t, f, task.TaskID).Status
	f.holds.setLive(runID, nil)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if before != "working" || len(out.HeldNotices) != 0 || !out.HoldsDrained || out.TimedOut || out.SnapshotNeeded {
		t.Fatalf("run end repeated a blocked delivery: before=%s result=%+v", before, out)
	}
}

func TestTaskHoldReadinessRearmedContinuation(t *testing.T) {
	for _, reason := range []string{"starting", "run is still finishing"} {
		t.Run(reason, func(t *testing.T) {
			checkTaskRearmedContinuation(t, reason)
		})
	}
}

func checkTaskRearmedContinuation(t *testing.T, reason string) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
	blocked := h
	blocked.Actionable, blocked.Reason = false, reason
	f.holds.setLive(runID, []model.LiveHold{blocked})
	for cycle := 0; cycle < 3; cycle++ {
		task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID, TimeoutS: 60})
		if got := readObservation(t, f, task.TaskID); got.Status != "working" {
			t.Fatal("blocked continuation delivered", got)
		}
		requireObservationDeliveries(t, db, task.TaskID, 0)
		f.restart(t)
	}
	f.offset.Store(int64(60 * time.Second))
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(out.HeldNotices) != 0 || !out.TimedOut || out.SnapshotNeeded {
		t.Fatal("continuation forgot its previous delivery", out)
	}
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	f.holds.setLive(runID, []model.LiveHold{h})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
	requireObservationDeliveries(t, db, task.TaskID, 1)
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("recovered hold delivered twice", got)
	}
}

func TestTaskHoldReadinessRecoversBetweenWaits(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
	blocked := h
	blocked.Actionable, blocked.Reason = false, "starting"
	f.holds.setLive(runID, []model.LiveHold{blocked})
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID, TimeoutS: 60})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("blocked hold delivered before deadline", got)
	}
	f.offset.Store(int64(60 * time.Second))
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(out.HeldNotices) != 0 || !out.TimedOut || out.SnapshotNeeded {
		t.Fatal("blocked hold delivered at deadline", out)
	}
	f.restart(t)
	f.holds.setLive(runID, []model.LiveHold{h})
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
	requireObservationDeliveries(t, db, task.TaskID, 1)
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("recovery delivered more than once", got)
	}
}
