package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
	"time"
)

func TestReviewUpstreamRetryProjectsFreshAttempt(t *testing.T) {
	for _, phase := range []wf.NodePhase{wf.NodeRunning, wf.NodeFailed} {
		t.Run(string(phase), func(t *testing.T) {
			checkReviewFreshAttempt(t, phase)
		})
	}
}

func checkReviewFreshAttempt(t *testing.T, phase wf.NodePhase) {
	w, plan, h := upstreamGraph()
	old := w.Status.Nodes["gen"]
	old.StartedAt = meta.NewTime(time.Unix(110, 0))
	old.FinishedAt = meta.NewTime(time.Unix(120, 0))
	old.Outputs = &wf.Outputs{ExitCode: new("0")}
	w.Status.Nodes["gen"] = old
	before, err := Project(t.Context(), Projection{Plan: plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen", nil})
	if err != nil {
		t.Fatal(err)
	}
	fresh := *old.DeepCopy()
	fresh.Phase = phase
	fresh.StartedAt = meta.NewTime(time.Unix(200, 0))
	fresh.FinishedAt = meta.Time{}
	fresh.Outputs = nil
	if phase == wf.NodeFailed {
		fresh.FinishedAt = meta.NewTime(time.Unix(210, 0))
		fresh.Outputs = &wf.Outputs{ExitCode: new("7")}
	}
	retry.Status.Nodes["gen"] = fresh
	after, err := Project(t.Context(), Projection{Plan: plan, Workflow: retry, Previous: before.Steps, PreviousNodes: before.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	want := stepmodel.StepRunning
	if phase == wf.NodeFailed {
		want = stepmodel.StepFailed
	}
	checkReviewFreshState(t, after, want)
}

func checkReviewFreshState(t *testing.T, after Observation, want stepmodel.StepStatus) {
	t.Helper()
	for _, n := range after.Nodes {
		if n.NodeID == "gen" && n.Status != want {
			t.Errorf("restarted gen: projected=%s want=%s", n.Status, want)
		}
	}
	for _, s := range after.Steps {
		if s.Path == "gen" && s.Status != want {
			t.Errorf("run_get gen row: projected=%s want=%s", s.Status, want)
		}
	}
}
