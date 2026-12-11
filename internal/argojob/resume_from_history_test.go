package argojob_test

import (
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestFromStepRetainsFailedHeldAttempt(t *testing.T) {
	f := upstreamResumeFixture(t)
	if err := argojob.New(f.config).HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	nodes, err := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for _, n := range nodes {
		if n.NodeID == f.request.Hold.NodeID {
			if len(n.History) != 1 || n.History[0].Status != stepmodel.StepFailed || n.History[0].Message != "failed (held)" || n.History[0].Exit == nil || *n.History[0].Exit != f.request.Hold.OriginalExit {
				t.Fatal("held failure retained as running", n)
			}
		}
	}
	w := f.config.Workflows.(*fake.Workflows).Object
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	out := project(t, argojob.Projection{Workflow: w, Plan: r.Admission.Plan, PreviousNodes: nodes})
	for _, s := range out.Steps {
		if s.Path == f.request.Hold.Step && (len(s.Attempts) != 2 || s.Attempts[0].Status != stepmodel.StepFailed) {
			t.Fatal("history view lost failed status", s)
		}
	}
}
