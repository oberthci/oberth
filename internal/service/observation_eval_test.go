package service_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestTaskAnyHoldReadiness(t *testing.T) {
	for _, reason := range []string{"run is still finishing", "starting"} {
		t.Run(reason, func(t *testing.T) {
			f, _, h := observationHoldFixture(t)
			h.Actionable, h.Reason = false, reason
			f.holds.setLive(runID, []model.LiveHold{h})
			task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "any"})
			if got := readObservation(t, f, task.TaskID); got.Status != "working" {
				t.Fatal("unchanged blocked hold completed any wait", got)
			}
			h.Actionable, h.Reason = true, ""
			f.holds.setLive(runID, []model.LiveHold{h})
			first := readObservation(t, f, task.TaskID)
			out := observationPayload[apicontract.WaitResult](t, first)
			if out.TimedOut || out.SnapshotNeeded {
				t.Fatal("usable hold did not complete any wait", out)
			}
			if got := readObservation(t, f, task.TaskID); !bytes.Equal(first.Result, got.Result) {
				t.Fatal("completed any wait changed on redelivery")
			}
			next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "any", TimeoutS: 1})
			if got := readObservation(t, f, next.TaskID); got.Status != "working" {
				t.Fatal("unchanged usable hold completed another any wait", got)
			}
			f.offset.Store(int64(time.Second))
			if out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID)); !out.TimedOut || out.SnapshotNeeded {
				t.Fatal("quiet any wait deadline changed", out)
			}
		})
	}
}

func TestTaskAnyIgnoresMovingOpenBy(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "any"})
	f.offset.Store(int64(time.Second))
	h.OpenBy = h.OpenBy.Add(time.Second)
	f.holds.setLive(runID, []model.LiveHold{h})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("moving open_by completed unchanged hold", got.Status)
	}
	h.Generation++
	f.holds.setLive(runID, []model.LiveHold{h})
	if got := readObservation(t, f, task.TaskID); got.Status != "completed" {
		t.Fatal("new hold entry was ignored", got.Status)
	}
}
