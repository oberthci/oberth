package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailedStepWithoutCauseHasSharedReason(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		for _, kind := range []string{"empty", "reason", "detail", "detail-with-notice", "evidence", "passed", "running", "skipped"} {
			t.Run(reader.Identity+kind, func(t *testing.T) { checkNoCauseCase(t, reader, kind) })
		}
	}
}
func noCauseStep(kind string) stepmodel.RunStep {
	step := stepmodel.RunStep{Path: "build", Name: "build", Status: stepmodel.StepFailed}
	switch kind {
	case "reason":
		step.DisplayReason = "exited with code 2"
	case "detail":
		step.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "image"}
	case "detail-with-notice":
		step.DisplayReason = "No known cause. Open the log."
		step.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "image"}
	case "evidence":
		step.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Evidence: "Synthetic captured failure"}
	case "passed":
		step.Status = stepmodel.StepPassed
	case "running":
		step.Status = stepmodel.StepRunning
	case "skipped":
		step.Status = stepmodel.StepSkipped
	}
	return step
}
func checkNoCauseCase(t *testing.T, reader actor.Actor, kind string) {
	t.Helper()
	const fallback = "No known cause. Open the log."
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.DisplayReason = "opaque"
	r.Detail = ""
	r.Diagnostic = nil
	step := noCauseStep(kind)
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	for _, view := range failureReadViews(t, f, reader) {
		if view.DisplayReason == fallback {
			t.Error("step fallback changed the overall run reason")
		}
		if len(view.Steps) != 0 {
			got := view.Steps[0]
			if (got.DisplayReason == fallback) != (kind == "empty") {
				t.Errorf("%s wrong step fallback: reason=%q detail=%q", kind, got.DisplayReason, got.Detail)
			}
		}
	}
	meta := service.NativeLogMeta(step, logcontract.Meta{})
	if (meta.Reason == "No cause and no log recorded.") != (kind == "empty") || meta.Reason == fallback {
		t.Errorf("%s wrong log fallback: %+v", kind, meta)
	}
	if strings.Contains(meta.Detail, fallback) {
		t.Fatal("fallback duplicated into detail")
	}
}
