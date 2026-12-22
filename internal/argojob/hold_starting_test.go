package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestQueuedHoldNativeResumeContinuity(t *testing.T) {
	for _, change := range []string{"live", "stale generation", "missing Pod", "replaced Pod", "expired hold", "unarmed step"} {
		t.Run(change, func(t *testing.T) {
			f := liveResume(t)
			owner := f.config.Runs.(*statefake.Runs)
			r, err := owner.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			r.Status = stepmodel.RunQueued
			owner.SeedRun(r)
			e := newTestExecutor(t, f.config)
			holds, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(holds) != 1 || holds[0].State != "held" {
				t.Fatal("native hold not offered while queued", holds)
			}
			f.request.Hold = holds[0]
			changeQueuedNativeHold(t, f, change)
			checkQueuedNativeResume(t, f, e, change)
			current, err := owner.Run(t.Context(), r.ID)
			compositionOK(t, err)
			if current.Status != stepmodel.RunQueued {
				t.Fatal("native resume required a projection update", current.Status)
			}
		})
	}
}

func changeQueuedNativeHold(t *testing.T, f *liveResumeFixture, change string) {
	t.Helper()
	switch change {
	case "stale generation", "expired hold":
		f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
			generation, remaining := int64(2), int64(60000)
			if change == "expired hold" {
				generation, remaining = 1, 0
			}
			_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
			return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": generation, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": remaining, "original_exit": 7})
		}
	case "missing Pod":
		f.pods.Object = nil
	case "replaced Pod":
		f.pods.Object.UID = "replacement-uid"
	case "unarmed step":
		owner := f.config.Runs.(*statefake.Runs)
		r, err := owner.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		r.Admission.Plan.Entries[0].HoldArmed = false
		owner.SeedRun(r)
	}
}

func checkQueuedNativeResume(t *testing.T, f *liveResumeFixture, e *argojob.Executor, change string) {
	t.Helper()
	err := e.HoldResume(t.Context(), f.request)
	if change == "live" {
		if err != nil || f.writes != 1 || f.dispatches != 1 {
			t.Fatal("live queued hold did not dispatch once", err, f.writes, f.dispatches)
		}
	} else if err == nil || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("changed hold crossed acceptance fence", err, f.writes, f.dispatches)
	}
}
