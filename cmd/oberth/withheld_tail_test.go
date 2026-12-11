package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWithheldUnknownHoldTailIsFinite(t *testing.T) {
	for _, whole := range []bool{false, true} {
		t.Run(map[bool]string{false: "selected", true: "whole run"}[whole], func(t *testing.T) {
			f, _, caller := unknownHoldLogReader(t, true)
			// Start with a real unknown-hold projection and apply the independent
			// credential qualification pinned by TestPatchOnlyHoldKeepsWithheldReason.
			payload := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_get", apicontract.RunGetArgs{ID: f.run.ID})
			var record apicontract.RunRecord
			if err := json.Unmarshal(payload, &record); err != nil || len(record.Steps) != 1 || record.Steps[0].Status != stepmodel.StepUnknown || record.Steps[0].HoldAvailabilityUnknown {
				t.Fatal("fixture must expose unknown state on the wire", string(payload), err)
			}
			record.Steps[0].CredentialIntent = true
			record.Steps[0].DisplayReason = admissioncontract.CredentialWithheldReason
			bindings := f.svc.Bindings()
			bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: record}
			app, out, diagnostic := fixtureCaller(t, bindings, caller)
			waits := 0
			app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
			args := []string{"log", f.run.ID}
			if !whole {
				args = append(args, "build")
			}
			code := app.run(t.Context(), append(args, "--tail"))
			if code != 0 || waits != 0 || strings.Count(out.String(), unknownStoredOutput+unknownStoredBanner) != 1 {
				t.Fatalf("withheld unknown tail waited: code=%d waits=%d out=%q diagnostic=%q", code, waits, out.String(), diagnostic.String())
			}
		})
	}
}

func TestHeldTailStepUsesStatus(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPending, stepmodel.StepQueued, stepmodel.StepRunning, stepmodel.StepHeld, stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepSkipped, stepmodel.StepUnknown} {
		for _, reason := range []string{"", "hold state unknown", admissioncontract.CredentialWithheldReason} {
			step := stepmodel.RunStep{Status: status, DisplayReason: reason}
			want := status == stepmodel.StepHeld || status == stepmodel.StepUnknown
			if got := heldTailStep(step); got != want {
				t.Errorf("status=%s reason=%q: snapshot=%v want %v", status, reason, got, want)
			}
			run := stepmodel.RunSummary{Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{step}}
			if heldTailSnapshot(run, apicontract.RunLogsArgs{Tail: new(false)}) || heldTailSnapshot(run, apicontract.RunLogsArgs{}) {
				t.Fatal("head or default log became a snapshot", status, reason)
			}
		}
	}
}
