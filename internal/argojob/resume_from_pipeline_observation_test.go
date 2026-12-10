package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Validate the Linux command fixture's observation/persistence path on every
// platform; the separate native test executes capture and artifact consumers.
func TestResumeFromStepPipelineObservation(t *testing.T) {
	f := newPatchFixture(t)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.binding.RunID, Step: "test", NodeID: "test", PodUID: "uid-test", Generation: 1}}
	_, native := preparePipelineResume(t, f, h)
	original := native.w.DeepCopy()
	pipelineObserve(t, f, original, nil)
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.Assisted = true
	r.Assistance.Cycles = []model.AssistCycle{{Sequence: 1, Actor: "fixer", NativeUID: f.binding.Workflow.UID}}
	f.runs.SeedRun(r)
	retry, _, err := planFromStep(t.Context(), original, fromStepInput{r.Admission.Plan, h, "gen"})
	if err != nil {
		t.Fatal(err)
	}
	if err = bindUpstreamAttempts(original, retry, "cycle-1"); err != nil {
		t.Fatal(err)
	}
	if err = f.runs.OpenNodeAttempts(t.Context(), r.ID, 1, map[string]int{"gen": 2, "build": 2, "test": 2}); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"gen", "build", "test"} {
		n := original.Status.Nodes[id]
		n.Phase, n.StartedAt, n.FinishedAt, n.Outputs = wf.NodeRunning, meta.NewTime(time.Unix(200+int64(i)*20, 0)), meta.Time{}, nil
		retry.Status.Nodes[id] = n
		running := pipelineObserve(t, f, retry, nil)
		requirePipelineStep(t, running, id, stepmodel.StepRunning)
		n.Phase, n.FinishedAt, n.Outputs = wf.NodeSucceeded, meta.NewTime(n.StartedAt.Add(5*time.Second)), &wf.Outputs{ExitCode: new("0")}
		retry.Status.Nodes[id] = n
		passed := pipelineObserve(t, f, retry, nil)
		requirePipelineStep(t, passed, id, stepmodel.StepPassed)
	}
	checkPipelinePassed(t, f, retry)
}
