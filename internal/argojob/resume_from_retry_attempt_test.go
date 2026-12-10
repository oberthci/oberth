package argojob

import (
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
	"time"
)

func TestResumeFromStepRetriedProducerProjectsActualChild(t *testing.T) {
	w, plan, h := upstreamGraph()
	producer := w.Status.Nodes["gen"]
	producer.Type, producer.Children = wf.NodeTypeRetry, []string{"gen-0", "gen-1"}
	w.Status.Nodes["gen"] = producer
	for i, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeSucceeded} {
		id := fmt.Sprintf("gen-%d", i)
		w.Status.Nodes[id] = wf.NodeStatus{ID: id, Name: fmt.Sprintf("pipeline.gen(%d)", i), Type: wf.NodeTypePod, TemplateName: "leaf", BoundaryID: "pipeline", Phase: phase, Children: []string{"build"}, StartedAt: meta.NewTime(time.Unix(110+int64(i)*10, 0)), FinishedAt: meta.NewTime(time.Unix(115+int64(i)*10, 0))}
	}
	before, err := Project(t.Context(), Projection{Plan: plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen", nil})
	if err != nil {
		t.Fatal(err)
	}
	if err = bindUpstreamAttempts(retry, "cycle-1"); err != nil {
		t.Fatal(err)
	}
	producer.Phase, producer.Children = wf.NodeRunning, []string{"gen-0"}
	retry.Status.Nodes["gen"] = producer
	fresh := w.Status.Nodes["gen-0"]
	fresh.Phase, fresh.StartedAt, fresh.FinishedAt = wf.NodeRunning, meta.NewTime(time.Unix(200, 0)), meta.Time{}
	retry.Status.Nodes["gen-0"] = fresh
	after, err := Project(t.Context(), Projection{Plan: plan, Workflow: retry, Previous: before.Steps, PreviousNodes: before.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	assertUpstreamStatus(t, after, "gen", stepmodel.StepRunning)
	fresh.Phase, fresh.FinishedAt, fresh.Outputs = wf.NodeSucceeded, meta.NewTime(time.Unix(210, 0)), &wf.Outputs{ExitCode: new("0")}
	retry.Status.Nodes["gen-0"] = fresh
	done, err := Project(t.Context(), Projection{Plan: plan, Workflow: retry, Previous: after.Steps, PreviousNodes: after.Nodes})
	if err != nil {
		t.Fatal(err)
	}
	assertUpstreamStatus(t, done, "gen", stepmodel.StepPassed)
}

func assertUpstreamStatus(t *testing.T, o Observation, path string, want stepmodel.StepStatus) {
	t.Helper()
	for _, s := range o.Steps {
		if s.Path == path {
			if s.Status != want {
				t.Fatal("new native child hidden by prior attempts", s)
			}
			return
		}
	}
	t.Fatal("missing row", path)
}
