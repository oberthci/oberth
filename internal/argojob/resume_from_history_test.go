package argojob_test

import (
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestFromStepRetainsFailedHeldAttempt(t *testing.T) {
	f := upstreamResumeFixture(t)
	before, err := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	nodes, err := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	checkFailedHeldReceipt(t, f, nodes)
	checkUnchangedFromStepHistory(t, before, nodes, f.request.Hold.NodeID)
	w := f.config.Workflows.(*fake.Workflows).Object
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	steps, err := f.config.Runs.Steps(t.Context(), r.ID)
	compositionOK(t, err)
	out := project(t, argojob.Projection{Workflow: w, Plan: r.Admission.Plan, PreviousNodes: nodes, Previous: steps})
	for _, s := range out.Steps {
		if s.Path == f.request.Hold.Step && (len(s.Attempts) != 2 || s.Attempts[0].Status != stepmodel.StepFailed) {
			t.Fatal("history view lost failed status", s)
		}
	}
}

func checkFailedHeldReceipt(t *testing.T, f *liveResumeFixture, nodes []stateport.Node) {
	t.Helper()
	for _, n := range nodes {
		if n.NodeID == f.request.Hold.NodeID {
			if len(n.History) != 1 || n.History[0].Status != stepmodel.StepFailed || n.History[0].Message != "failed (held)" {
				t.Fatal("held failure retained as running", n)
			}
		}
	}
}

func checkUnchangedFromStepHistory(t *testing.T, before, after []stateport.Node, held string) {
	t.Helper()
	for _, old := range before {
		if old.NodeID == held {
			continue
		}
		for _, n := range after {
			if n.NodeID == old.NodeID && !stateport.SameNodeHistory([]stateport.Node{old}, n.History) {
				t.Fatal("upstream retry rewrote unrelated receipt", old, n)
			}
		}
	}
}

func TestFromStepWorkflowConflictKeepsHeldEvidence(t *testing.T) {
	f := upstreamResumeFixture(t)
	native := f.config.Workflows.(*fake.Workflows)
	native.BeforePatch = func() { native.Object.ResourceVersion = "changed" }
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("stale workflow dispatched")
	}
	nodes, err := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for _, n := range nodes {
		if n.NodeID == f.request.Hold.NodeID && (n.Status != stepmodel.StepRunning || len(n.History) != 0 || n.Exit != nil) {
			t.Fatal("refused dispatch finalized the live attempt", n)
		}
	}
	// The same held command must remain available for an ordinary live resume.
	native.BeforePatch = nil
	f.request.FromStep = ""
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	if f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("refusal changed ordinary resume", f.dispatches, f.pods.Deletes)
	}
}
