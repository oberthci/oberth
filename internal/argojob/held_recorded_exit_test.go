package argojob_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHeldReceiptFirstRecordedExitSurvivesUpgrade(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "failed", true: "cancelled"}[cancel], func(t *testing.T) {
			f := newHeldDeathFixture(t)
			// Captured through the v0.30.51 heldCommandDiagnosis and real store:
			// the receipt arrived before the Pod termination, while the run was live.
			body, err := os.ReadFile("testdata/held-receipt-first-v03051.json")
			compositionOK(t, err)
			var saved argojob.Observation
			compositionOK(t, json.Unmarshal(body, &saved))
			compositionOK(t, f.s.SaveProgress(t.Context(), f.b.RunID, stateport.Progress{Steps: saved.Steps}))
			seq, err := f.s.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: f.b.RunID, Nodes: len(saved.Nodes)})
			compositionOK(t, err)
			compositionOK(t, f.s.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: f.b.RunID, Sequence: seq, Nodes: saved.Nodes}))
			f.reopen(t)
			want := stepmodel.RunFailed
			if cancel {
				r, err := f.s.Run(t.Context(), f.b.RunID)
				compositionOK(t, err)
				_, err = f.s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
				compositionOK(t, err)
				f.w.Spec.Shutdown = wf.ShutdownStrategyTerminate
				want = stepmodel.RunCancelled
			}
			f.n.Phase, f.n.FinishedAt = wf.NodeFailed, meta.NewTime(time.Unix(110, 0))
			heldDeathSnapshot("oom", &f.n, f.pod)
			f.receipt.ExitCode, f.n.Outputs = new("137"), f.receipt
			f.w.Status.Phase, f.w.Status.Nodes[f.n.ID] = wf.WorkflowFailed, f.n
			f.e.ProcessForTest(t.Context(), f.w.Name)
			r, err := f.s.Run(t.Context(), f.b.RunID)
			compositionOK(t, err)
			if f.finished != 1 || r.Status != want {
				t.Fatalf("recorded receipt exit stopped finalization: callbacks=%d run=%s", f.finished, r.Status)
			}
			steps, err := f.s.Steps(t.Context(), f.b.RunID)
			compositionOK(t, err)
			if steps[0].Status != stepmodel.StepFailed || steps[0].DisplayReason != "exited with code 2" {
				t.Fatal("hold-end OOM relabelled the command exit", steps)
			}
			assertOriginalHeldFailure(t, steps[0].Diagnostic)
			assertSecondaryOOM(t, steps[0].Diagnostic)
			nodes, err := f.s.Nodes(t.Context(), f.b.RunID)
			compositionOK(t, err)
			if nodes[0].Exit == nil || *nodes[0].Exit != 2 {
				t.Fatal("recorded exit replaced", nodes)
			}
			if err := f.s.ProjectCI(t.Context(), stateport.Action{}, r.ID); err == nil {
				t.Fatal("failed held run became promotion evidence")
			}
		})
	}
}

func TestLateHeldOOMReceiptAfterPodCollection(t *testing.T) {
	in := endedHoldInput(t, "hold released")
	in.Pods[0].Status.ContainerStatuses[0].State.Terminated.Reason = "OOMKilled"
	n := in.Workflow.Status.Nodes["held"]
	receipt := n.Outputs
	n.Outputs = nil
	in.Workflow.Status.Nodes[n.ID] = n
	before := project(t, in)
	if before.Steps[0].DisplayReason != "out of memory" {
		t.Fatal("missing Pod diagnosis", before.Steps[0])
	}
	in.Previous, in.PreviousNodes, in.Pods = before.Steps, before.Nodes, nil
	n.Outputs = receipt
	in.Workflow.Status.Nodes[n.ID] = n
	after := project(t, in)
	if after.Steps[0].DisplayReason != "exited with code 2" || after.Reason != "exited with code 2" {
		t.Fatal("hold-end OOM relabelled the command exit", after.Reason, after.Steps[0])
	}
	assertSecondaryOOM(t, after.Steps[0].Diagnostic)
	checkHoldEndingEvidence(t, after, "hold released")
}

// assertSecondaryOOM: the hold-end kill stays evidence beside the command exit.
func assertSecondaryOOM(t *testing.T, d *stepmodel.NativeDiagnostic) {
	t.Helper()
	if d == nil || d.Cause != "oom" || !slices.ContainsFunc(d.FailureFacts, func(fact stepmodel.FailureFact) bool {
		return fact.Kind == "Pod" && fact.Reason == "OOMKilled" && fact.ExitCode != nil && *fact.ExitCode == 137
	}) {
		t.Fatal("OOM kill lost as secondary evidence", d)
	}
}
