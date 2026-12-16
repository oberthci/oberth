package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestResumeStartFailureSettlesAcceptedRun(t *testing.T) {
	t.Parallel()
	s, in, native, pods := resumeRecoveryFixture(t)
	cause := errors.New("native read unavailable")
	native.GetError = cause
	config := resumeRecoveryConfig(s, native, pods)
	config.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return saveResumeFinish(ctx, s, id, o)
	}}
	if err := newTestExecutor(t, config).ApplyResume(t.Context(), in.RunID); !errors.Is(err, cause) {
		t.Fatal("native failure lost", err)
	}
	r, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	if r.Status != stepmodel.RunFailed || r.DisplayReason != "resume could not start" || r.Detail != cause.Error() {
		t.Fatal("accepted resume did not settle", r.Status, r.DisplayReason, r.Detail)
	}
	if native.Patches != 0 || pods.Deletes != 0 {
		t.Fatal("failed native read changed the Workflow or Pods")
	}
	stats, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Repositories: []string{r.Repo}, Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	compositionOK(t, err)
	if stats.Totals.Resumes != 1 || stats.Totals.StepsContinued != 0 {
		t.Fatalf("resume never started: resumes=%d steps continued after a resume=%d", stats.Totals.Resumes, stats.Totals.StepsContinued)
	}
}

func TestTerminalResumeStatsWaitForStepExecution(t *testing.T) {
	t.Parallel()
	s, in, native, pods := resumeRecoveryFixture(t)
	r, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	q := stateport.AssistStatsFilter{Repositories: []string{r.Repo}, Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(24 * time.Hour)}
	check := func(want int) {
		t.Helper()
		stats, err := s.AssistStats(t.Context(), q)
		compositionOK(t, err)
		if stats.Totals.Resumes != 1 || stats.Totals.StepsContinued != want || len(stats.Repositories) != 1 || stats.Repositories[0].StepsContinued != want {
			t.Fatalf("want %d executed continuations: %+v", want, stats)
		}
	}
	check(0)
	compositionOK(t, newTestExecutor(t, resumeRecoveryConfig(s, native, pods)).ApplyResume(t.Context(), in.RunID))
	check(0)
	// The predecessor's successful steps do not prove a resumed step executed.
	compositionOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "a", Status: stepmodel.StepPassed, StartedAt: new(r.CreatedAt.Add(-time.Hour))}, {Path: "b", Status: stepmodel.StepQueued}}}))
	check(0)
	compositionOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "a", Status: stepmodel.StepPassed, StartedAt: new(r.CreatedAt.Add(-time.Hour))}, {Path: "b", Status: stepmodel.StepRunning, StartedAt: new(r.CreatedAt.Add(time.Minute))}}}))
	check(0) // A running node timestamp still is not container evidence.
	timing := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "observed", Sequence: 1,
		Attempts: []stepmodel.NativeAttemptTiming{{Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: new(r.CreatedAt.Add(time.Minute))}}}}}
	compositionOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: timing, Steps: map[string]stepmodel.NativeTiming{"b": timing}}))
	check(1)
}
