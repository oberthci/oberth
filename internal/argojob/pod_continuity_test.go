package argojob_test

import (
	"context"
	"errors"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestPodContinuityThroughNativeFinish(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"proven", "recovered", "replaced", "missing", "unreadable", "source-free", "foreign"} {
		for _, unarmed := range []bool{false, true} {
			name := mode + "/armed"
			if unarmed {
				name = mode + "/unarmed"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				conditionalFinish(t, conditionalEvidenceCase{name: name, capture: "restart-container", continuity: mode, unarmed: unarmed, excluded: !unarmed && mode != "proven" && mode != "recovered"})
			})
		}
	}
}

func TestRecoveredSourceDownloadKeepsRecordedAssistance(t *testing.T) {
	t.Parallel()
	conditionalFinish(t, conditionalEvidenceCase{name: "recovered-assisted", capture: "restart-container", continuity: "recovered", inspect: true, excluded: true})
}

// The existing delivery index retains first physical identities even when no
// observer saw the first execution. Reopen it before the native finish reads.
func conditionalContinuity(t *testing.T, c *argojob.Config, w *wf.Workflow, tc conditionalEvidenceCase) []*core.Pod {
	t.Helper()
	var n wf.NodeStatus
	for _, node := range w.Status.Nodes {
		n = node
	}
	pod := nativePod(w, n, 0)
	live := w.DeepCopy()
	live.Status.Phase = wf.WorkflowRunning
	identity, err := argojob.DeliveryIdentity(live, pod)
	compositionOK(t, err)
	identity.Kind, identity.Delivered = "source", true
	identity.StartedAt, identity.FinishedAt = compositionClock(), compositionClock()
	directory := t.TempDir()
	logs, err := runlog.Open(t.Context(), directory, 4096)
	compositionOK(t, err)
	if tc.continuity == "recovered" {
		_, _, err := logs.BeginSourceDelivery(t.Context(), identity)
		compositionOK(t, err)
		compositionOK(t, logs.Close())
		logs, err = runlog.Open(t.Context(), directory, 4096)
		compositionOK(t, err)
		registered, done, err := logs.BeginSourceDelivery(t.Context(), identity)
		compositionOK(t, err)
		compositionOK(t, logs.RecordInfrastructure(t.Context(), registered))
		done()
	}
	if tc.continuity != "missing" {
		if tc.continuity == "foreign" {
			identity.WorkflowUID = "foreign-workflow"
		}
		compositionOK(t, logs.RecordInfrastructure(t.Context(), identity))
		if tc.continuity == "replaced" {
			identity.PodUID = "unobserved-original-pod"
			compositionOK(t, logs.RecordInfrastructure(t.Context(), identity))
		}
	}
	compositionOK(t, logs.Close())
	logs, err = runlog.Open(t.Context(), directory, 4096)
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, logs.Close()) })
	c.Infrastructure = logs
	if tc.continuity == "unreadable" {
		c.Infrastructure = unreadableDeliveries{logs}
	}
	return []*core.Pod{pod}
}

type unreadableDeliveries struct{ *runlog.Store }

func (unreadableDeliveries) Deliveries(context.Context, string) ([]runlog.InfrastructureReceipt, error) {
	return nil, errors.New("delivery index unreadable")
}

func TestPodContinuityRequiresCompleteIdentity(t *testing.T) {
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowSucceeded
	n := nativeNode("build", ".build", wf.NodeSucceeded, 100)
	w.Status.Nodes[n.ID] = n
	w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{{Name: "source", ArtifactLocation: wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth"}}}}
	pod := nativePod(w, n, 0)
	receipt := runlog.InfrastructureReceipt{RunID: "run", WorkflowUID: string(w.UID), NodeID: n.ID, Step: "build", PodUID: string(pod.UID), Kind: "source", Delivered: true}

	changes := map[string]func(*argojob.Projection, *runlog.InfrastructureReceipt){
		"complete":   func(_ *argojob.Projection, _ *runlog.InfrastructureReceipt) {},
		"run":        func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.RunID = "foreign" },
		"workflow":   func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.WorkflowUID = "foreign" },
		"node":       func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.NodeID = "foreign" },
		"path":       func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.Step = "foreign" },
		"kind":       func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.Kind = "secret" },
		"uid":        func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.PodUID = "foreign" },
		"restart":    func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.PodRestarts = 1 },
		"uncertain":  func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.Uncertain = true },
		"unfinished": func(_ *argojob.Projection, r *runlog.InfrastructureReceipt) { r.Delivered = false },
		"optional": func(in *argojob.Projection, _ *runlog.InfrastructureReceipt) {
			in.Workflow.Spec.Templates[0].Inputs.Artifacts[0].Optional = true
		},
		"missing-pod": func(in *argojob.Projection, _ *runlog.InfrastructureReceipt) {
			in.Pods = nil
			in.PreviousNodes = []stateport.Node{{NodeID: n.ID, Path: "build", PodUID: string(pod.UID), PodContinuity: true, Attempt: 1, Status: stepmodel.StepRunning}}
		},
		"unreadable": func(in *argojob.Projection, _ *runlog.InfrastructureReceipt) { in.DeliveryEvidenceUnavailable = true },
		"offloaded": func(in *argojob.Projection, _ *runlog.InfrastructureReceipt) {
			in.Workflow.Status.OffloadNodeStatusVersion = "unknown"
		},
	}
	for field, change := range changes {
		t.Run(field, func(t *testing.T) {
			r := receipt
			in := argojob.Projection{RunID: "run", Workflow: w.DeepCopy(), Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}}}, Pods: []*core.Pod{pod}}
			change(&in, &r)
			in.Infrastructure = []runlog.InfrastructureReceipt{r}
			out := project(t, in)
			if len(out.Nodes) != 1 || out.Nodes[0].PodContinuity != (field == "complete") {
				t.Fatal("wrong physical Pod proof", field, out.Nodes)
			}
			if (stateport.ArmedStepExclusion(in.Plan, out.Nodes).Reason != "") != (field != "complete") {
				t.Fatal("unproven identity became evidence", field, out.Nodes)
			}
		})
	}
}
