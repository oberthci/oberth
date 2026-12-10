package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func ReviewPlanLaterUpstreamForTest(t *testing.T, w *wf.Workflow, plan admissioncontract.Plan, nodes []stateport.Node) (*wf.Workflow, map[string]int) {
	t.Helper()
	h := model.LiveHold{HeldNotice: model.HeldNotice{Step: "test", NodeID: "test"}}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen", nodes})
	if err != nil {
		t.Fatal(err)
	}
	if err := bindUpstreamAttempts(retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	markers, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]int{}
	for id, a := range markers {
		if a.Cycle == 2 {
			selected[id] = a.Attempt
		}
	}
	return retry, selected
}

func TestReviewSkippedRetryChildExecutesInLaterCycle(t *testing.T) {
	t.Run("actual-dispatch-selection", func(t *testing.T) { reviewReappearingChild(t, false) })
	t.Run("control-open-retained-child-in-current-cycle", func(t *testing.T) { reviewReappearingChild(t, true) })
}

func reviewReappearingChild(t *testing.T, reopenRetained bool) {
	t.Helper()
	in, first := reviewFirstSkippedCycle(t)
	skipped := reviewSkippedReceipt(t, first.Nodes)
	retry, opened := reviewOpenReappearingCycle(t, in, first, reopenRetained)
	reviewExecuteReappearingCycle(in.Workflow, retry)
	after, err := Project(t.Context(), Projection{Plan: in.Plan, Workflow: retry, Previous: first.Steps, PreviousNodes: opened})
	if err != nil {
		t.Fatal(err)
	}
	for pass := range 2 {
		t.Logf("second cycle replay=%d complete=%v", pass, after.Complete)
		assertUpstreamStatus(t, after, "gen", stepmodel.StepPassed)
		reviewCheckReappearingReceipt(t, after.Nodes, skipped)
		after, err = Project(t.Context(), Projection{Plan: in.Plan, Workflow: retry, Previous: after.Steps, PreviousNodes: after.Nodes})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func reviewFirstSkippedCycle(t *testing.T) (Projection, Observation) {
	t.Helper()
	in := fewerRetryChildrenProjection(t)
	// The producer/build passed but the downstream command holds again.
	in.Workflow.Status.Phase = wf.WorkflowRunning
	for _, id := range []string{in.Workflow.Name, "test"} {
		n := in.Workflow.Status.Nodes[id]
		n.Phase, n.Outputs, n.FinishedAt = wf.NodeRunning, nil, meta.Time{}
		in.Workflow.Status.Nodes[id] = n
	}
	first, err := Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return in, first
}

func reviewSkippedReceipt(t *testing.T, nodes []stateport.Node) stateport.Node {
	t.Helper()
	for _, n := range nodes {
		if n.NodeID == "gen-1" && n.Status == stepmodel.StepSkipped && n.NeverRunSkip {
			return n
		}
	}
	t.Fatal("first retry did not close unused child")
	return stateport.Node{}
}

func reviewOpenReappearingCycle(t *testing.T, in Projection, first Observation, reopenRetained bool) (*wf.Workflow, []stateport.Node) {
	t.Helper()
	w := in.Workflow.DeepCopy()
	original, _, h := upstreamGraph()
	// Restore the controller's edge from the retained setup node to gen.
	setup := w.Status.Nodes["setup"]
	setup.Children = original.Status.Nodes["setup"].Children
	w.Status.Nodes["setup"] = setup
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{in.Plan, h, "gen", first.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	if err = bindUpstreamAttempts(retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	markers, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	if reopenRetained {
		skipped := reviewSkippedReceipt(t, first.Nodes)
		markers["gen-1"] = upstreamAttempt{Attempt: skipped.Attempt + 1, Cycle: 2}
		if err = saveUpstreamAttempts(retry, markers); err != nil {
			t.Fatal(err)
		}
	}
	selected := map[string]int{}
	for id, a := range markers {
		if a.Cycle == 2 {
			selected[id] = a.Attempt
		}
	}
	opened, valid := stateport.OpenNodeAttemptSet(first.Nodes, 2, selected)
	if !valid {
		t.Fatal("second opening rejected")
	}
	return retry, opened.Nodes
}

func reviewExecuteReappearingCycle(w, retry *wf.Workflow) {
	parent := w.Status.Nodes["gen"]
	parent.Phase, parent.Children = wf.NodeSucceeded, []string{"gen-0", "gen-1"}
	retry.Status.Nodes["gen"] = parent
	child := w.Status.Nodes["gen-0"]
	child.ID, child.Name = "gen-1", "pipeline.gen(1)"
	retry.Status.Nodes[child.ID] = child
	for _, id := range []string{"gen-0", "gen-1", "build", "test"} {
		n := w.Status.Nodes[id]
		if id == "gen-1" {
			n = child
		}
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		if id == "gen-0" {
			n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		}
		n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(300, 0)), meta.NewTime(time.Unix(310, 0))
		retry.Status.Nodes[id] = n
	}
	root := retry.Status.Nodes[retry.Name]
	root.Phase = wf.NodeSucceeded
	retry.Status.Nodes[retry.Name] = root
	retry.Status.Phase = wf.WorkflowSucceeded
}

func reviewCheckReappearingReceipt(t *testing.T, nodes []stateport.Node, skipped stateport.Node) {
	t.Helper()
	for _, n := range nodes {
		if n.NodeID != "gen-1" {
			continue
		}
		if n.RestartCycle != 2 || n.Attempt <= skipped.Attempt || n.Status != stepmodel.StepPassed || len(n.History) != len(skipped.History)+1 {
			t.Fatal("reappearing executed child reused a prior cycle's terminal skipped receipt", n)
		}
		history := append(append([]stateport.Node{}, skipped.History...), skipped)
		history[len(history)-1].History = nil
		if !stateport.SameNodeHistory(history, n.History) {
			t.Fatal("prior receipt changed", n)
		}
		return
	}
	t.Fatal("reappearing child receipt disappeared")
}
