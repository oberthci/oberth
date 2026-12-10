package argojob_test

import (
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReviewSkippedRetryChildDurableLaterExecution(t *testing.T) {
	s, native, id, path := newUpstreamLifecycleFixture(t, true)
	w := native.Object
	parent := w.Status.Nodes["gen"]
	parent.Children = []string{"gen-0"}
	w.Status.Nodes["gen"] = parent
	delete(w.Status.Nodes, "gen-1")
	finishUpstreamWorkflow(w, wf.WorkflowSucceeded)
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowRunning, meta.Time{}
	for _, id := range []string{w.Name, "test"} {
		n := w.Status.Nodes[id]
		n.Phase, n.FinishedAt, n.Outputs = wf.NodeRunning, meta.Time{}, nil
		w.Status.Nodes[id] = n
	}
	first := projectStoredUpstream(t, s, id, w)
	checkUnusedChildReceipt(t, first.Nodes)
	persistOrderObservation(t, s, id, first)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	// This store fixture admits undecorated containers. Supply the planner's
	// arming facts here; the separate graph test already pins the armed path.
	plan := r.Admission.Plan
	plan.Entries = slices.Clone(plan.Entries)
	for i := range plan.Entries {
		plan.Entries[i].HoldArmed, plan.Entries[i].HoldEligible = true, true
	}
	retry, selected := argojob.ReviewPlanLaterUpstreamForTest(t, w, plan, first.Nodes)
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: id, Revision: r.Revision, Step: "test", NodeID: "test", PodUID: "second-held-test", Kind: "cycle", FromStep: "gen", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 2}}))
	compositionOK(t, s.OpenNodeAttempts(t.Context(), id, 2, selected))
	reviewFinishStoredReappearingCycle(w, retry)
	after := projectStoredUpstream(t, s, id, retry)
	persistOrderObservation(t, s, id, after)
	seq, err := s.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: id, Nodes: len(after.Nodes)})
	compositionOK(t, err)
	compositionOK(t, s.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: id, Sequence: seq, Nodes: after.Nodes}))
	compositionOK(t, s.CompleteEvidence(t.Context(), stateport.Action{}, stateport.EvidenceCompletion{RunID: id, Sequence: seq}))
	compositionOK(t, s.Close())
	s, err = store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer s.Close()
	steps, err := s.Steps(t.Context(), id)
	compositionOK(t, err)
	reviewCheckStoredReappearingRows(t, steps)
	nodes, err := s.Nodes(t.Context(), id)
	compositionOK(t, err)
	reviewCheckStoredReappearingReceipt(t, nodes)
}

func reviewCheckStoredReappearingRows(t *testing.T, steps []stepmodel.RunStep) {
	t.Helper()
	for _, step := range steps {
		if step.Path == "gen" {
			t.Logf("durable gen after reopen: status=%s", step.Status)
			if step.Status != stepmodel.StepPassed {
				t.Errorf("successful producer persisted as %s", step.Status)
			}
		}
	}
}

func reviewCheckStoredReappearingReceipt(t *testing.T, nodes []stateport.Node) {
	t.Helper()
	for _, n := range nodes {
		if n.NodeID == "gen-1" {
			t.Logf("durable executed child after reopen: attempt=%d cycle=%d status=%s history=%d", n.Attempt, n.RestartCycle, n.Status, len(n.History))
			if n.RestartCycle != 2 || n.Status != stepmodel.StepPassed || len(n.History) != 2 {
				t.Error("durable child execution overwrote old skipped identity")
			}
		}
	}
}

func reviewFinishStoredReappearingCycle(w, retry *wf.Workflow) {
	// Model Argo's second explicit retry: it now uses both children.
	for nodeID, n := range w.Status.Nodes {
		retry.Status.Nodes[nodeID] = n
	}
	child := w.Status.Nodes["gen-0"]
	child.ID, child.Name = "gen-1", w.Name+".gen(1)"
	retry.Status.Nodes[child.ID] = child
	parent := retry.Status.Nodes["gen"]
	parent.Children = []string{"gen-0", "gen-1"}
	retry.Status.Nodes["gen"] = parent
	finishUpstreamWorkflow(retry, wf.WorkflowSucceeded)
	for nodeID, n := range retry.Status.Nodes {
		n.StartedAt, n.FinishedAt = meta.NewTime(compositionClock().Add(time.Minute)), meta.NewTime(compositionClock().Add(2*time.Minute))
		if nodeID == "gen-0" {
			n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		}
		retry.Status.Nodes[nodeID] = n
	}
}
