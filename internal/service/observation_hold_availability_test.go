package service_test

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestTaskHeldNoticeUsesCurrentAvailability(t *testing.T) {
	for _, source := range []string{"journal", "saved"} {
		for _, reason := range []string{model.HoldSecretStepReason, model.HoldDeadlineReason} {
			t.Run(source+"/"+reason, func(t *testing.T) {
				checkTaskHeldAvailability(t, source, reason)
			})
		}
	}
}

func checkTaskHeldAvailability(t *testing.T, source, reason string) {
	t.Helper()
	f, _, h := observationHoldFixture(t)
	if source == "journal" {
		if err := f.s.Held(t.Context(), h.Notice()); err != nil {
			t.Fatal(err)
		}
	}
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	h.Actionable, h.Reason = false, reason
	f.holds.setLive(runID, []model.LiveHold{h})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.Notice())
}

func TestTaskHeldNoticeKeepsOtherGenerationAvailability(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	h.Actionable, h.Reason = false, model.HoldSecretStepReason
	if err := f.s.Held(t.Context(), h.Notice()); err != nil {
		t.Fatal(err)
	}
	current := h
	current.Generation++
	current.Actionable, current.Reason = true, ""
	f.holds.setLive(runID, []model.LiveHold{current})
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(out.HeldNotices) != 2 || !reflect.DeepEqual(out.HeldNotices[0], h.Notice()) || !reflect.DeepEqual(out.HeldNotices[1], current.Notice()) {
		t.Fatalf("current availability changed another generation: %+v", out.HeldNotices)
	}
}
