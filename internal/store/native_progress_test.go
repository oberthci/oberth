package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"testing"
	"time"
)

func TestSavedNativeProjectionSurvivesReopen(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "native-reopen")
	steps := []stepmodel.RunStep{{Path: "build", Name: "Compile", Status: stepmodel.StepFailed, DisplayReason: "exited with code 7", Detail: "full native diagnostic", AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: "node", PodName: "pod", Status: stepmodel.StepFailed}}, Logs: []stepmodel.LogSelector{{NodeID: "node", PodName: "pod", Container: "main"}}}}
	steps[0].Report = &stepmodel.StepReport{Parameter: "journey", Value: "checksums"}
	requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: steps}))
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	got, err := reopened.Steps(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(got, steps) {
		t.Fatal("display projection changed", got)
	}
	run, err := reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if run.Failed != 1 || run.Pending != 0 || run.Revision != r.Revision {
		t.Fatal("projection counts or revision differ", run)
	}
}

func TestFailedStepStartsReadsSavedProjection(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepFailed} {
		t.Run(string(status), func(t *testing.T) {
			s, r := assistFixture(t)
			starts, err := s.FailedStepStarts(t.Context(), r.ID)
			requireOK(t, err)
			if len(starts) != 0 {
				t.Fatal("an unobserved run gained failed step timings", starts)
			}
			start := time.Date(2026, 11, 27, 0, 0, 0, 123, time.UTC)
			steps := []stepmodel.RunStep{
				{Path: "build", Status: status, StartedAt: &start},
				{Path: "test", Status: stepmodel.StepFailed},
			}
			requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: steps}))
			starts, err = s.FailedStepStarts(t.Context(), r.ID)
			requireOK(t, err)
			if want := stepmodel.FailedStepStarts(steps); !reflect.DeepEqual(starts, want) {
				t.Fatalf("failed starts: %v, want %v", starts, want)
			}
		})
	}
}

func TestSavedSchedulingDeadlineSurvivesReopen(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r, _ := accepted(t, s, "scheduling-deadline-reopen")
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", ResourceWait: &stepmodel.ResourceWaitFact{Since: time.Unix(100, 0).UTC(), Resource: "cpu", Request: 3020}, Constraints: []string{"cpu"}, WorkflowUID: "workflow-uid", NativeUID: "pod-uid"}
	steps := []stepmodel.RunStep{{Path: "build", Name: "Compile", Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureDeadline, DisplayReason: "Timed out waiting for CPU", Diagnostic: d, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: "node", PodName: "pod", Status: stepmodel.StepFailed}}}}
	requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: steps}))
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	got, err := reopened.Steps(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(got, steps) {
		t.Fatal("persisted scheduling deadline lost native facts", got)
	}
}
