package argojob

import (
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
	"time"
)

func fewerRetryChildrenStart(t *testing.T) (*wf.Workflow, fromStepInput) {
	t.Helper()
	w, plan, h := upstreamGraph()
	producer := w.Status.Nodes["gen"]
	producer.Type, producer.Children = wf.NodeTypeRetry, []string{"gen-0", "gen-1"}
	w.Status.Nodes["gen"] = producer
	for i, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeSucceeded} {
		id := fmt.Sprintf("gen-%d", i)
		code := "0"
		if i == 0 {
			code = "7"
		}
		w.Status.Nodes[id] = wf.NodeStatus{ID: id, Name: fmt.Sprintf("pipeline.gen(%d)", i), Type: wf.NodeTypePod, TemplateName: "leaf", BoundaryID: "pipeline", Phase: phase, Children: []string{"build"}, StartedAt: meta.NewTime(time.Unix(110+int64(i)*10, 0)), FinishedAt: meta.NewTime(time.Unix(115+int64(i)*10, 0)), Outputs: &wf.Outputs{ExitCode: new(code)}}
	}
	for id, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod && n.Phase == wf.NodeSucceeded {
			n.StartedAt, n.FinishedAt, n.Outputs = meta.NewTime(time.Unix(130, 0)), meta.NewTime(time.Unix(140, 0)), &wf.Outputs{ExitCode: new("0")}
			w.Status.Nodes[id] = n
		}
	}
	return w, fromStepInput{plan, h, "gen", nil}
}

func fewerRetryChildrenProjection(t *testing.T) Projection {
	t.Helper()
	w, from := fewerRetryChildrenStart(t)
	plan := from.plan
	before, err := Project(t.Context(), Projection{Plan: plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	retry, _, err := planFromStep(t.Context(), w, from)
	if err != nil {
		t.Fatal(err)
	}
	if err = bindUpstreamAttempts(retry, "cycle-1"); err != nil {
		t.Fatal(err)
	}
	markers, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]int{}
	for id, a := range markers {
		selected[id] = a.Attempt
	}
	opened, valid := stateport.OpenNodeAttemptSet(before.Nodes, 1, selected)
	if !valid {
		t.Fatal("opening rejected")
	}
	// The repaired producer passes its first Argo retry child. Argo never creates gen-1.
	producer := w.Status.Nodes["gen"]
	producer.Phase, producer.Children = wf.NodeSucceeded, []string{"gen-0"}
	retry.Status.Nodes["gen"] = producer
	for _, id := range []string{"gen-0", "build", "test"} {
		n := w.Status.Nodes[id]
		n.Phase, n.StartedAt, n.FinishedAt, n.Outputs = wf.NodeSucceeded, meta.NewTime(time.Unix(200, 0)), meta.NewTime(time.Unix(210, 0)), &wf.Outputs{ExitCode: new("0")}
		retry.Status.Nodes[id] = n
	}
	root := retry.Status.Nodes[retry.Name]
	root.Phase = wf.NodeSucceeded
	retry.Status.Nodes[retry.Name] = root
	retry.Status.Phase = wf.WorkflowSucceeded
	control, err := Project(t.Context(), Projection{Plan: plan, Workflow: retry})
	if err != nil {
		t.Fatal(err)
	}
	if !control.Complete {
		t.Fatal("fixture: native snapshot lacks final evidence")
	}
	return Projection{Plan: plan, Workflow: retry, Previous: before.Steps, PreviousNodes: opened.Nodes}
}

func TestReviewUpstreamFewerRetryChildrenCompletesEvidence(t *testing.T) {
	in := fewerRetryChildrenProjection(t)
	after, err := Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	assertUpstreamStatus(t, after, "gen", stepmodel.StepPassed)
	for _, n := range after.Nodes {
		if n.NodeID == "gen-1" {
			t.Logf("removed retry child: attempt=%d status=%s history=%d exit=%v", n.Attempt, n.Status, len(n.History), n.Exit)
		}
	}
	if !after.Complete {
		t.Error("successful upstream retry with fewer children cannot complete evidence")
	}
	again, err := Project(t.Context(), Projection{Plan: in.Plan, Workflow: in.Workflow, Previous: after.Steps, PreviousNodes: after.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	if !again.Complete {
		t.Error("cold replay still cannot complete evidence")
	}
}
