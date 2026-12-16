package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// A first cancel of a live resumed run is a Stop: exit handlers still run and
// the run ends when its workflow does, as for every other live run.
func TestCancelLiveResumedWorkflowKeepsStopAndOwner(t *testing.T) {
	s, in, native, pods := resumeRecoveryFixture(t)
	c := resumeRecoveryConfig(s, native, pods)
	compositionOK(t, newTestExecutor(t, c).ApplyResume(t.Context(), in.RunID))
	run, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	stop, err := s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision})
	compositionOK(t, err)
	b := in.Predecessor
	b.RunID, b.Revision.Commit = run.ID, in.Commit
	b.Identity, b.SpecSHA256 = run.Admission.Digest, run.Admission.SpecDigest
	svc := conditionalService(t, s, s)
	c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.Cancel(t.Context(), b, stop.Value == stateport.ObligationTerminate))
	e.ProcessForTest(t.Context(), "cancel:"+run.ID)
	if native.Object.Spec.Shutdown != wf.ShutdownStrategyStop || native.Patches != 2 {
		t.Fatal("live stop was escalated or repeated", native.Object.Spec.Shutdown, native.Patches)
	}
	run, err = s.Run(t.Context(), run.ID)
	compositionOK(t, err)
	if run.FinishedAt != nil || e.TrackingForTest(b.Workflow.Name) {
		t.Fatal("live resumed run ended or was rebuilt before its workflow ended", run.Status, run.FinishedAt)
	}
}
