package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type verdictCancellation struct {
	name     string
	shutdown wf.ShutdownStrategy
	accepted bool
}

func verdictCancellations() []verdictCancellation {
	return []verdictCancellation{{name: "none"}, {name: "Stop", shutdown: wf.ShutdownStrategyStop}, {name: "Terminate", shutdown: wf.ShutdownStrategyTerminate}, {name: "durable", accepted: true}}
}

func TestSucceededWorkflowPreservesNativeFailureHandling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                string
		phases              []wf.NodePhase
		ordinary, cancelled stepmodel.RunStatus
	}{
		{"passed", []wf.NodePhase{wf.NodeSucceeded}, stepmodel.RunPassed, stepmodel.RunPassed},
		{"passed and skipped", []wf.NodePhase{wf.NodeSucceeded, wf.NodeSkipped}, stepmodel.RunPassed, stepmodel.RunPassed},
		{"passed and failed", []wf.NodePhase{wf.NodeSucceeded, wf.NodeFailed}, stepmodel.RunPassed, stepmodel.RunCancelled},
		{"passed and errored", []wf.NodePhase{wf.NodeSucceeded, wf.NodeError}, stepmodel.RunPassed, stepmodel.RunCancelled},
		{"passed and unknown", []wf.NodePhase{wf.NodeSucceeded, "unknown"}, stepmodel.RunPassed, stepmodel.RunPassed},
		{"passed and running", []wf.NodePhase{wf.NodeSucceeded, wf.NodeRunning}, stepmodel.RunPassed, stepmodel.RunPassed},
		{"passed and pending", []wf.NodePhase{wf.NodeSucceeded, wf.NodePending}, stepmodel.RunPassed, stepmodel.RunPassed},
		{"failed", []wf.NodePhase{wf.NodeFailed}, stepmodel.RunFailed, stepmodel.RunCancelled},
		{"failed and skipped", []wf.NodePhase{wf.NodeFailed, wf.NodeSkipped}, stepmodel.RunFailed, stepmodel.RunCancelled},
		{"skipped", []wf.NodePhase{wf.NodeSkipped}, stepmodel.RunPassed, stepmodel.RunPassed},
		{"empty", nil, stepmodel.RunPassed, stepmodel.RunPassed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range verdictCancellations() {
				w := nativeWorkflow()
				w.Status.Phase, w.Spec.Shutdown = wf.WorkflowSucceeded, mode.shutdown
				root := wf.Template{Name: "pipeline", DAG: &wf.DAGTemplate{}}
				w.Status.Nodes[w.Name] = wf.NodeStatus{ID: w.Name, Name: w.Name, TemplateName: "pipeline", Type: wf.NodeTypeDAG, Phase: wf.NodeSucceeded}
				plan := admissioncontract.Plan{Exact: true}
				for i, phase := range tc.phases {
					path := []string{"build", "test"}[i]
					root.DAG.Tasks = append(root.DAG.Tasks, wf.DAGTask{Name: path, Template: "build"})
					n := nativeNode(path, "."+path, phase, int64(i+1))
					n.BoundaryID = w.Name
					w.Status.Nodes[n.ID] = n
					plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: path, Name: path})
				}
				w.Spec.Templates = append(w.Spec.Templates, root)
				out := project(t, argojob.Projection{Plan: plan, Workflow: w, CancellationAccepted: mode.accepted})
				want := tc.ordinary
				if mode.accepted || mode.shutdown.Enabled() {
					want = tc.cancelled
				}
				if out.Status != want || out.Phase != stepmodel.NativeSucceeded {
					t.Fatalf("%s: verdict %s, want %s; native phase %s; steps %+v", mode.name, out.Status, want, out.Phase, out.Steps)
				}
			}
		})
	}
}

func toleratedWorkflow(kind string, phase wf.NodePhase, allow *wf.ContinueOn) (*wf.Workflow, admissioncontract.Plan) {
	w := nativeWorkflow()
	root := wf.Template{Name: "pipeline", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "build", Template: "build", ContinueOn: allow}}}}
	parent := wf.NodeStatus{ID: w.Name, Name: w.Name, TemplateName: "pipeline", Type: wf.NodeTypeDAG, Phase: wf.NodeSucceeded}
	n := nativeNode("leaf", ".build", phase, 1)
	n.Outputs, n.BoundaryID = &wf.Outputs{ExitCode: new("7")}, w.Name
	path := "build"
	switch kind {
	case "steps":
		root.DAG, root.Steps = nil, []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "build", Template: "build", ContinueOn: allow}}}}
		parent.Type, n.Name, path = wf.NodeTypeSteps, w.Name+"[0].build", "[0].build"
	case "nested":
		root.DAG.Tasks[0].Name, root.DAG.Tasks[0].Template = "group", "nested"
		w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "nested", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "build", Template: "build"}}}})
		w.Status.Nodes["group"] = wf.NodeStatus{ID: "group", Name: w.Name + ".group", TemplateName: "nested", Type: wf.NodeTypeDAG, Phase: phase, BoundaryID: w.Name}
		n.Name, n.BoundaryID, path = w.Name+".group.build", "group", "group.build"
	case "loop":
		root.DAG.Tasks[0].WithParam = "[\"x\"]"
		n.Name, path = w.Name+".build(0:x)", "build"
	case "retry":
		n.Name = w.Name + ".build(0)"
		w.Status.Nodes["retry"] = wf.NodeStatus{ID: "retry", Name: w.Name + ".build", TemplateName: "build", Type: wf.NodeTypeRetry, Phase: phase, BoundaryID: w.Name, Children: []string{n.ID}}
	}
	w.Spec.Entrypoint = "pipeline"
	w.Spec.Templates = append(w.Spec.Templates, root)
	w.Status.Phase = wf.WorkflowSucceeded
	w.Status.Nodes[parent.ID], w.Status.Nodes[n.ID] = parent, n
	return w, admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: path, Name: "build", Dynamic: kind == "loop"}}}
}

type continueCase struct {
	name   string
	phase  wf.NodePhase
	allow  *wf.ContinueOn
	passed bool
}

func TestDeclaredContinueOnKeepsSucceededWorkflowPassed(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"dag", "steps", "nested", "loop", "retry"} {
		for _, tc := range []continueCase{
			{"failed", wf.NodeFailed, &wf.ContinueOn{Failed: true}, true},
			{"error", wf.NodeError, &wf.ContinueOn{Error: true}, true},
			{"failed is not error", wf.NodeFailed, &wf.ContinueOn{Error: true}, false},
			{"error is not failed", wf.NodeError, &wf.ContinueOn{Failed: true}, false},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) { checkDeclaredContinueOn(t, kind, tc) })
		}
	}
}

func checkDeclaredContinueOn(t *testing.T, kind string, tc continueCase) {
	t.Helper()
	for _, mode := range verdictCancellations() {
		w, plan := toleratedWorkflow(kind, tc.phase, tc.allow)
		w.Spec.Shutdown = mode.shutdown
		out := project(t, argojob.Projection{Workflow: w, Plan: plan, CancellationAccepted: mode.accepted})
		want := stepmodel.RunPassed
		if !tc.passed {
			want = stepmodel.RunFailed
			if mode.accepted || mode.shutdown.Enabled() {
				want = stepmodel.RunCancelled
			}
		}
		if out.Status != want || len(out.Steps) != 1 || out.Steps[0].Status != stepmodel.StepFailed {
			t.Fatalf("%s/%s: %s, want %s; steps %+v", kind, mode.name, out.Status, want, out.Steps)
		}
		if want == stepmodel.RunPassed && out.Failure != nil {
			t.Fatal("tolerated failure became run failure", out.Failure)
		}
	}
}

func TestContinueOnDoesNotApplyToOtherInvocations(t *testing.T) {
	t.Parallel()
	for _, mode := range verdictCancellations() {
		w, plan := toleratedWorkflow("dag", wf.NodeFailed, &wf.ContinueOn{Failed: true})
		w.Spec.Templates[len(w.Spec.Templates)-1].DAG.Tasks = append(w.Spec.Templates[len(w.Spec.Templates)-1].DAG.Tasks, wf.DAGTask{Name: "mandatory", Template: "build"})
		n := nativeNode("mandatory", ".mandatory", wf.NodeFailed, 1)
		n.BoundaryID = w.Name
		w.Status.Nodes[n.ID] = n
		plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: "mandatory"})
		w.Spec.Shutdown = mode.shutdown
		out := project(t, argojob.Projection{Workflow: w, Plan: plan, CancellationAccepted: mode.accepted})
		want := stepmodel.RunFailed
		if mode.accepted || mode.shutdown.Enabled() {
			want = stepmodel.RunCancelled
		}
		if out.Status != want {
			t.Fatal(mode.name, out.Status, want)
		}
	}
}

func TestMissingOrCyclicBoundaryCannotDeclareTolerance(t *testing.T) {
	t.Parallel()
	for _, boundary := range []string{"absent", "leaf"} {
		w, plan := toleratedWorkflow("dag", wf.NodeFailed, &wf.ContinueOn{Failed: true})
		n := w.Status.Nodes["leaf"]
		n.BoundaryID = boundary
		w.Status.Nodes[n.ID] = n
		out := project(t, argojob.Projection{Workflow: w, Plan: plan, CancellationAccepted: true})
		if out.Status != stepmodel.RunCancelled {
			t.Fatal(boundary, out)
		}
	}
}

func TestContinueOnUsesRetryResultRatherThanAttemptPhase(t *testing.T) {
	t.Parallel()
	for _, allow := range []*wf.ContinueOn{{Error: true}, {Failed: true}} {
		for _, mode := range verdictCancellations() {
			w, plan := toleratedWorkflow("retry", wf.NodeFailed, allow)
			retry := w.Status.Nodes["retry"]
			retry.Phase = wf.NodeError
			w.Status.Nodes[retry.ID] = retry
			w.Spec.Shutdown = mode.shutdown
			out := project(t, argojob.Projection{Workflow: w, Plan: plan, CancellationAccepted: mode.accepted})
			want := stepmodel.RunPassed
			if !allow.Error {
				want = stepmodel.RunFailed
				if mode.accepted || mode.shutdown.Enabled() {
					want = stepmodel.RunCancelled
				}
			}
			if out.Status != want {
				t.Fatal("retry invocation phase lost", mode.name, allow, out.Status, want)
			}
		}
	}
}
