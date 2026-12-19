package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

// A push resume of a run its hold ended (#2618) takes the hold's stop off the
// live Workflow: Argo's retry clears it only in its own copy, and a stop left
// on the live spec would stop the successor at once.
func TestPushResumeOfAHoldEndedRunClearsTheStop(t *testing.T) {
	t.Parallel()
	in := resumeFixture(t, resumeDAG)
	in.Workflow.Spec.Shutdown = wf.ShutdownStrategyStop
	in.Workflow.Annotations["oberth.ci/hold-end"] = "hold released"
	in.Workflow.Annotations["oberth.ci/hold-go-on"] = `[{"node":"other","uid":"pod-other","generation":1}]`
	s, in, native, pods := resumeRecoveryFixtureOf(t, in)
	compositionOK(t, newTestExecutor(t, resumeRecoveryConfig(s, native, pods)).ApplyResume(t.Context(), in.RunID))
	w := native.Object
	if w.Spec.Shutdown != "" || w.Annotations["oberth.ci/hold-end"] != "" || w.Annotations["oberth.ci/hold-go-on"] != "" {
		t.Fatal("the hold's stop outlived the resume", w.Spec.Shutdown, w.Annotations)
	}
}
