package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestFromStepOutcomeUsesOnlyAcceptedCycle(t *testing.T) {
	for _, scenario := range []string{"accepted", "later cycle", "other workflow", "unclaimed", "unmarked", "stale held Pod"} {
		t.Run(scenario, func(t *testing.T) {
			checkFromStepOutcomeScope(t, scenario)
		})
	}
}

func checkFromStepOutcomeScope(t *testing.T, scenario string) {
	t.Helper()
	w := &wf.Workflow{Status: wf.WorkflowStatus{Nodes: wf.Nodes{"test": {ID: "test", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}}}}
	if err := saveUpstreamAttempts(w, map[string]upstreamAttempt{"test": {Attempt: 2, Cycle: 1}}); err != nil {
		t.Fatal(err)
	}
	c := model.AssistCycle{RunID: "run", Step: "test", NodeID: "test", PodUID: "old", NativeUID: "native", Sequence: 1, Generation: 1, Outcome: "open", Actor: "fixer"}
	w, c, holds, want := fromStepOutcomeScenario(scenario, w, c)
	runs := statefake.NewRuns(func() time.Time { return time.Unix(1, 0) })
	r := stateport.Run{}
	r.ID = "run"
	r.Assistance.Cycles = []model.AssistCycle{c}
	runs.SeedRun(r)
	reporter := &timingHoldReporter{}
	e := newTestExecutor(t, Config{Runs: runs, Reporter: reporter})
	t.Cleanup(e.queue.ShutDown)
	t.Cleanup(e.collector.queue.ShutDown)
	tr := &tracking{binding: nativebinding.RunBinding{RunID: "run", Workflow: nativebinding.Object{UID: "native"}}}
	if err := e.reportUpstreamCycles(t.Context(), tr, w, holds); err != nil {
		t.Fatal(err)
	}
	if want == "" {
		if len(reporter.results) != 0 {
			t.Fatal("unrelated cycle received outcome", reporter.results)
		}
		return
	}
	if len(reporter.results) != 1 {
		t.Fatal(reporter.results)
	}
	got := reporter.results[0]
	if got.State != want || got.PodUID != "old" || got.Generation != 1 || got.Step != "test" || want == "failed" && got.OriginalExit != 7 {
		t.Fatal("native result lost accepted hold identity", got)
	}
}

func fromStepOutcomeScenario(scenario string, w *wf.Workflow, c model.AssistCycle) (*wf.Workflow, model.AssistCycle, []model.LiveHold, string) {
	holds := []model.LiveHold{}
	want := ""
	switch scenario {
	case "accepted":
		want = "passed"
	case "later cycle":
		c.Sequence = 2
	case "other workflow":
		c.NativeUID = "other"
	case "unclaimed":
		c.Actor = ""
	case "unmarked":
		delete(w.Annotations, upstreamAttemptsAnnotation)
	case "stale held Pod":
		n := w.Status.Nodes["test"]
		n.Phase = wf.NodeRunning
		w.Status.Nodes["test"] = n
		holds = []model.LiveHold{{HeldNotice: model.HeldNotice{NodeID: "test", PodUID: c.PodUID}, State: "held", OriginalExit: 7}}

	}
	return w, c, holds, want
}

func TestFromStepNativeOutcome(t *testing.T) {
	for _, tc := range []struct {
		name          string
		phase         wf.NodePhase
		exit          *string
		held, unknown bool
		want          string
	}{
		{"running", wf.NodeRunning, nil, false, false, ""},
		{"held again", wf.NodeRunning, nil, true, false, "failed"},
		{"held unknown", wf.NodeRunning, nil, true, true, ""},
		{"passed", wf.NodeSucceeded, nil, false, false, "passed"},
		{"failed", wf.NodeFailed, new("7"), false, false, "failed"},
		{"exit missing", wf.NodeError, nil, false, false, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := wf.NodeStatus{ID: "test", Phase: tc.phase, Outputs: &wf.Outputs{ExitCode: tc.exit}}
			holds := []model.LiveHold{}
			if tc.held {
				holds = append(holds, model.LiveHold{HeldNotice: model.HeldNotice{NodeID: n.ID, PodUID: "fresh"}, State: "held", AvailabilityUnknown: tc.unknown, OriginalExit: 7})
			}
			got, ready := upstreamOutcome(n, holds, "old")
			if ready != (tc.want != "") || got.State != tc.want {
				t.Fatal(got, ready)
			}
			if tc.want == "failed" && got.OriginalExit != 7 {
				t.Fatal("native failure lost exit", got)
			}
		})
	}
}

func TestFromStepResetFailureStaysInCycle(t *testing.T) {
	for _, tc := range []struct {
		name          string
		producerCycle int64
		want          bool
	}{
		{"same reset", 1, true}, {"later reset", 2, false}, {"unmarked", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &wf.Workflow{Status: wf.WorkflowStatus{Nodes: wf.Nodes{"producer": {ID: "producer", Type: wf.NodeTypePod, Phase: wf.NodeFailed, Outputs: &wf.Outputs{ExitCode: new("7")}}}}}
			attempts := map[string]upstreamAttempt{"consumer": {Attempt: 2, Cycle: 1}}
			if tc.producerCycle > 0 {
				attempts["producer"] = upstreamAttempt{Attempt: 2, Cycle: tc.producerCycle}
			}
			c := model.AssistCycle{NodeID: "consumer", Sequence: 1, PodUID: "old-consumer"}
			result, ready := upstreamCycleOutcome(w, nil, attempts, c)
			if ready != tc.want {
				t.Fatal("failure crossed accepted reset set", result, ready)
			}
			if ready && (result.State != "failed" || result.OriginalExit != 7) {
				t.Fatal(result)
			}
		})
	}
}
