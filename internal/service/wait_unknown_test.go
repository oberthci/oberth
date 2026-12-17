package service_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestTaskHeldWaitUnknownDoesNotCompleteHealthyRun(t *testing.T) {
	for _, when := range []string{"registration", "evaluation"} {
		for _, end := range []string{"hold", "finished", "deadline"} {
			t.Run(when+"/"+end, func(t *testing.T) {
				checkTaskHeldWaitUnknown(t, when, end)
			})
		}
	}
}

func checkTaskHeldWaitUnknown(t *testing.T, when, end string) {
	t.Helper()
	f, _, h := observationHoldFixture(t)
	f.holds.setLive(runID, nil)
	unknown := h
	unknown.State, unknown.Generation = "", 0
	unknown.AvailabilityUnknown, unknown.Actionable = true, false
	if when == "registration" {
		f.holds.setLive(runID, []model.LiveHold{unknown})
	}
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 10})
	f.holds.setLive(runID, []model.LiveHold{unknown})
	view, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || view.DisplayReason != "hold state unknown" {
		t.Fatal("unknown read was not reproduced", view, err)
	}
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("unconfirmed live read ended a healthy wait", got.Status)
	}
	f.offset.Store(int64(5 * time.Second))
	f.holds.setLive(runID, nil)
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("empty hold list ended a healthy wait", got.Status)
	}
	switch end {
	case "hold":
		f.holds.setLive(runID, []model.LiveHold{h})
	case "finished":
		if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed}); err != nil {
			t.Fatal(err)
		}
	case "deadline":
		f.offset.Store(int64(10 * time.Second))
	}
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	requireUnknownWaitResult(t, out, end, h.Notice())
}

func requireUnknownWaitResult(t *testing.T, out apicontract.WaitResult, end string, h model.HeldNotice) {
	t.Helper()
	if out.Run == nil || !out.SnapshotNeeded || out.HoldsDrained {
		t.Fatal("unknown observation lost its completeness warning", out)
	}
	switch end {
	case "hold":
		if len(out.HeldNotices) != 1 || !reflect.DeepEqual(out.HeldNotices[0], h) {
			t.Fatal("confirmed hold was not delivered", out)
		}
	case "finished":
		if out.Run.Status != stepmodel.RunPassed {
			t.Fatal("run end was not delivered", out)
		}
	}
	if end != "hold" && len(out.HeldNotices) != 0 {
		t.Fatal("unknown read invented a hold", out)
	}
}

func TestTaskHeldWaitReadFailureRemainsVisible(t *testing.T) {
	f, _, _ := observationHoldFixture(t)
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		return nil, errors.New("private observer failure\nprivate diagnostic")
	}
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 10})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("read failure became a hold notice", got.Status)
	}
	f.offset.Store(int64(10 * time.Second))
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if !out.SnapshotNeeded || out.Run == nil || out.Run.DisplayReason != "hold state unknown" || out.Run.Detail != "Live holds for a fix could not be verified. List holds or retry." || len(out.HeldNotices) != 0 {
		t.Fatal("read failure lost its short next action", out)
	}
}

func TestDirectHeldWaitStillReportsReadFailure(t *testing.T) {
	f := heldFixture(t)
	failure := publicerr.New(publicerr.Unavailable, "Hold read failed.", "List holds before waiting again.", errors.New("private observer failure\nprivate diagnostic"))
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		return nil, failure
	}
	out, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, time.Minute)
	if !errors.Is(err, failure) || out.Run != nil || len(out.HeldNotices) != 0 {
		t.Fatal("real read failure was hidden", out, err)
	}
	if got := publicerr.Classify(err).Error(); got != "unavailable: Hold read failed. - List holds before waiting again." || strings.ContainsAny(got, "\r\n") {
		t.Fatal("read failure lost its one-line action", got)
	}
}
