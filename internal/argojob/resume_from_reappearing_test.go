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

func ReviewPlanLaterUpstreamForTest(t *testing.T, w *wf.Workflow, plan admissioncontract.Plan) (*wf.Workflow, map[string]int) {
	t.Helper()
	h := model.LiveHold{HeldNotice: model.HeldNotice{Step: "test", NodeID: "test"}}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bindUpstreamAttempts(w, retry, "cycle-2"); err != nil {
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
	in := fewerRetryChildrenProjection(t)
	// Keep the run live: gen/build passed, but downstream test holds again.
	in.Workflow.Status.Phase = wf.WorkflowRunning
	liveRoot := in.Workflow.Status.Nodes[in.Workflow.Name]
	liveRoot.Phase = wf.NodeRunning
	in.Workflow.Status.Nodes[in.Workflow.Name] = liveRoot
	liveTest := in.Workflow.Status.Nodes["test"]
	liveTest.Phase, liveTest.Outputs, liveTest.FinishedAt = wf.NodeRunning, nil, meta.Time{}
	in.Workflow.Status.Nodes["test"] = liveTest
	first, err := Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	var skipped stateport.Node
	for _, n := range first.Nodes {
		if n.NodeID == "gen-1" {
			skipped = n
		}
	}
	if skipped.Status != stepmodel.StepSkipped || !skipped.NeverRunSkip {
		t.Fatal("first retry did not close unused child", skipped)
	}

	// The downstream command holds again, so the user explicitly retries gen.
	w := in.Workflow.DeepCopy()
	w.Status.Phase = wf.WorkflowRunning
	root := w.Status.Nodes[w.Name]
	root.Phase = wf.NodeRunning
	w.Status.Nodes[w.Name] = root
	held := w.Status.Nodes["test"]
	held.Phase, held.Outputs, held.FinishedAt = wf.NodeRunning, nil, meta.Time{}
	w.Status.Nodes["test"] = held
	original, _, h := upstreamGraph()
	// Restore the controller's edge from the retained setup node to gen.
	setup := w.Status.Nodes["setup"]
	setup.Children = original.Status.Nodes["setup"].Children
	w.Status.Nodes["setup"] = setup
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{in.Plan, h, "gen"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bindUpstreamAttempts(w, retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	markers, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	if reopenRetained {
		// Control only: include the retained child in the accepted opening.
		markers["gen-1"] = upstreamAttempt{Attempt: skipped.Attempt + 1, Cycle: 2}
		if err := saveUpstreamAttempts(retry, markers); err != nil {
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

	// This cycle needs two native children: gen-0 fails, gen-1 succeeds.
	parent := w.Status.Nodes["gen"]
	parent.Phase, parent.Children = wf.NodeSucceeded, []string{"gen-0", "gen-1"}
	retry.Status.Nodes["gen"] = parent
	second := w.Status.Nodes["gen-0"]
	second.ID, second.Name = "gen-1", "pipeline.gen(1)"
	w.Status.Nodes["gen-1"] = second
	for _, id := range []string{"gen-0", "gen-1", "build", "test"} {
		n := w.Status.Nodes[id]
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		if id == "gen-0" {
			n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		}
		n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(300, 0)), meta.NewTime(time.Unix(310, 0))
		retry.Status.Nodes[id] = n
	}
	root.Phase = wf.NodeSucceeded
	retry.Status.Nodes[retry.Name] = root
	retry.Status.Phase = wf.WorkflowSucceeded
	after, err := Project(t.Context(), Projection{Plan: in.Plan, Workflow: retry, Previous: first.Steps, PreviousNodes: opened.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	for pass := range 2 {
		for _, s := range after.Steps {
			if s.Path == "gen" {
				t.Logf("second cycle producer (replay=%d): status=%s attempts=%+v complete=%v", pass, s.Status, s.Attempts, after.Complete)
				if s.Status != stepmodel.StepPassed {
					t.Errorf("successful second-cycle producer is %s", s.Status)
				}
			}
		}
		for _, n := range after.Nodes {
			if n.NodeID == "gen-1" {
				t.Logf("reappearing child: attempt=%d cycle=%d status=%s history=%d exit=%v", n.Attempt, n.RestartCycle, n.Status, len(n.History), n.Exit)
				if n.RestartCycle != 2 || n.Attempt <= skipped.Attempt || n.Status != stepmodel.StepPassed || len(n.History) != len(skipped.History)+1 {
					t.Error("reappearing executed child reused a prior cycle's terminal skipped receipt")
				}
			}
		}
		after, err = Project(t.Context(), Projection{Plan: in.Plan, Workflow: retry, Previous: after.Steps, PreviousNodes: after.Nodes})
		if err != nil {
			t.Fatal(err)
		}
	}
}
