package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestResumeFromStepWarmObserverLoadsOpening(t *testing.T) {
	w, plan, h := upstreamGraph()
	old := w.Status.Nodes["gen"]
	old.StartedAt, old.FinishedAt, old.Outputs = meta.NewTime(time.Unix(110, 0)), meta.NewTime(time.Unix(120, 0)), &wf.Outputs{ExitCode: new("0")}
	w.Status.Nodes["gen"] = old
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
	runs := statefake.NewRuns(func() time.Time { return time.Unix(200, 0) })
	r := stateport.Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, Assisted: true}, HasAdmission: true, Admission: admissioncontract.PreparedView{Plan: plan}}
	r.ID, r.Status = "warm", stepmodel.RunRunning
	runs.SeedRun(r)
	change, valid := stateport.OpenNodeAttemptSet(before.Nodes, 1, map[string]int{"gen": 2, "build": 2, "test": 2})
	if !valid {
		t.Fatal("fixture did not open attempts")
	}
	runs.SeedNodes(r.ID, change.Nodes)
	// The warm observer missed the last old receipt before explicit dispatch.
	for i := range before.Nodes {
		if before.Nodes[i].NodeID == "gen" {
			before.Nodes[i].Exit = nil
		}
	}
	tr := &tracking{binding: nativebinding.RunBinding{RunID: r.ID}, plan: plan, previous: before.Steps, previousNodes: before.Nodes}
	fresh := old
	fresh.Phase, fresh.StartedAt, fresh.FinishedAt, fresh.Outputs = wf.NodeRunning, meta.NewTime(time.Unix(200, 0)), meta.Time{}, nil
	retry.Status.Nodes["gen"] = fresh
	observer := newTestExecutor(t, Config{Runs: runs, Progress: runs})
	after, err := observer.project(t.Context(), tr, retry, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = observer.saveObservation(t.Context(), tr, after); err != nil {
		t.Fatal("warm observer did not consume durable attempt opening", err)
	}
	checkWarmHistory(t, after)
}

func checkWarmHistory(t *testing.T, after Observation) {
	t.Helper()
	for _, n := range after.Nodes {
		if n.NodeID == "gen" && (len(n.History) != 1 || n.History[0].Exit == nil || *n.History[0].Exit != 0) {
			t.Fatal("warm snapshot lost prior receipt", n)
		}
	}
}
