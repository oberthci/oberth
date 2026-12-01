package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSucceededWorkflowRequiresPassingLogicalSteps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		phases []wf.NodePhase
		passed bool
	}{
		{"passed", []wf.NodePhase{wf.NodeSucceeded}, true},
		{"passed and skipped", []wf.NodePhase{wf.NodeSucceeded, wf.NodeSkipped}, true},
		{"passed and failed", []wf.NodePhase{wf.NodeSucceeded, wf.NodeFailed}, false},
		{"passed and errored", []wf.NodePhase{wf.NodeSucceeded, wf.NodeError}, false},
		{"passed and unknown", []wf.NodePhase{wf.NodeSucceeded, "unknown"}, false},
		{"passed and running", []wf.NodePhase{wf.NodeSucceeded, wf.NodeRunning}, false},
		{"passed and pending", []wf.NodePhase{wf.NodeSucceeded, wf.NodePending}, false},
		{"failed", []wf.NodePhase{wf.NodeFailed}, false},
		{"skipped", []wf.NodePhase{wf.NodeSkipped}, false},
		{"empty", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, shutdown := range []wf.ShutdownStrategy{"", wf.ShutdownStrategyStop, wf.ShutdownStrategyTerminate} {
				w := nativeWorkflow()
				w.Status.Phase, w.Spec.Shutdown = wf.WorkflowSucceeded, shutdown
				w.Status.Nodes[w.Name] = wf.NodeStatus{ID: w.Name, Name: w.Name, Type: wf.NodeTypeDAG, Phase: wf.NodeSucceeded}
				plan := admissioncontract.Plan{Exact: true}
				for i, phase := range tc.phases {
					path := []string{"build", "test"}[i]
					n := nativeNode(path, "."+path, phase, int64(i+1))
					w.Status.Nodes[n.ID] = n
					plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: path, Name: path})
				}
				out := project(t, argojob.Projection{Plan: plan, Workflow: w})
				want := stepmodel.RunFailed
				if tc.passed {
					want = stepmodel.RunPassed
				} else if shutdown.Enabled() {
					want = stepmodel.RunCancelled
				}
				if out.Status != want || out.Phase != stepmodel.NativeSucceeded {
					t.Fatalf("shutdown %q: verdict %s, want %s; native phase %s; steps %+v", shutdown, out.Status, want, out.Phase, out.Steps)
				}
			}
		})
	}
}
