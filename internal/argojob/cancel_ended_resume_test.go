package argojob_test

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestReviewCancelEndedResumedWorkflow(t *testing.T) {
	s, in, native, pods := resumeRecoveryFixture(t)
	c := resumeRecoveryConfig(s, native, pods)
	compositionOK(t, newTestExecutor(t, c).ApplyResume(t.Context(), in.RunID))
	run, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	_, err = s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision})
	compositionOK(t, err)
	native.Object.Status.Phase = wf.WorkflowFailed
	// This is the same recovery entry point called while rebuilding the server's
	// resumed runs. The test command supplies a deadline only to capture a hang.
	compositionOK(t, newTestExecutor(t, c).ApplyResume(t.Context(), in.RunID))
	t.Log("cancelled resumed run recovered with an already-ended native workflow")
}

func TestCancelEndedResumedWorkflowQueuesOwnerRecovery(t *testing.T) {
	s, in, native, pods := resumeRecoveryFixture(t)
	c := resumeRecoveryConfig(s, native, pods)
	compositionOK(t, newTestExecutor(t, c).ApplyResume(t.Context(), in.RunID))
	run, err := s.Run(t.Context(), in.RunID)
	compositionOK(t, err)
	_, err = s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision})
	compositionOK(t, err)
	native.Object.Status.Phase = wf.WorkflowFailed
	b := in.Predecessor
	b.RunID, b.Revision.Commit = run.ID, in.Commit
	b.Identity, b.SpecSHA256 = run.Admission.Digest, run.Admission.SpecDigest
	svc := conditionalService(t, s, s)
	c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.Cancel(t.Context(), b, true))
	// Cancel only posts a wake. The observer enters the resume owner later.
	if e.TrackingForTest(b.Workflow.Name) {
		t.Fatal("user cancellation synchronously rebuilt the resume owner")
	}
	e.ProcessForTest(t.Context(), "cancel:"+run.ID)
	run, err = s.Run(t.Context(), run.ID)
	compositionOK(t, err)
	if run.Status != stepmodel.RunCancelled || run.FinishedAt == nil {
		t.Fatal("resumed run did not finish through its owner", run.Status, run.FinishedAt)
	}
	if native.Patches != 1 || native.Posts != 0 {
		t.Fatal("ended resumed workflow was changed by cancellation", native.Patches, native.Posts)
	}
}
