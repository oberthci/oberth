package argojob_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

type restartLimitCapture struct {
	wf.WorkflowStatus
	KnownLimit struct {
		Initial, Unobserved      wf.NodeStatus
		FirstPod, ReplacementPod core.Pod
		Attempted, Recovered     *wf.NodeStatus
		DeleteUID                string
	}
}

// A final success with a lost restart counter cannot prove Pod continuity.
func TestUnrecordedPodReplacementExcludesArmedRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, capture string
		lostWrite     bool
	}{
		{name: "restart-deletion-survives-failed-status-write", capture: "restart-write-failed", lostWrite: true},
		{name: "missing-pending-pod-recreated", capture: "restart-pending-missed-pod", lostWrite: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile("testdata/armed-evidence-" + tc.capture + ".json")
			compositionOK(t, err)
			var f restartLimitCapture
			compositionOK(t, json.Unmarshal(raw, &f))
			assertUnrecordedReplacement(t, f)
			assertCapturedReplacementPods(t, f)
			if tc.lostWrite {
				assertLostRestartWrite(t, f)
			}
			// The first execution was not observed. Only this final native result reaches finish.
			t.Run("armed", func(t *testing.T) {
				t.Parallel()
				conditionalFinish(t, conditionalEvidenceCase{name: tc.name, capture: tc.capture, change: "unobserved-replacement", restarted: false, excluded: true})
			})
			t.Run("unarmed", func(t *testing.T) {
				t.Parallel()
				conditionalFinish(t, conditionalEvidenceCase{name: tc.name, capture: tc.capture, change: "unobserved-replacement", restarted: false, unarmed: true, excluded: false})
			})
		})
	}
}

func TestObservedPodReplacementExcludesArmedRun(t *testing.T) {
	t.Parallel()
	for _, capture := range []string{"restart-write-failed", "restart-pending-missed-pod"} {
		for _, unarmed := range []bool{false, true} {
			name := capture + "/armed"
			if unarmed {
				name = capture + "/unarmed"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				conditionalFinish(t, conditionalEvidenceCase{name: name, capture: capture, change: "observed-replacement", unarmed: unarmed, excluded: !unarmed})
			})
		}
	}
}

// Keep the captured container states and physical UIDs. Only their already
// asserted Workflow/node identity is rebound to the admitted composition.
func capturedReplacement(t *testing.T, s *store.Store, w *wf.Workflow, tc conditionalEvidenceCase) []*core.Pod {
	t.Helper()
	raw, err := os.ReadFile("testdata/armed-evidence-" + tc.capture + ".json")
	compositionOK(t, err)
	var f restartLimitCapture
	compositionOK(t, json.Unmarshal(raw, &f))
	assertUnrecordedReplacement(t, f)
	assertCapturedReplacementPods(t, f)
	var n wf.NodeStatus
	for _, node := range w.Status.Nodes {
		n = node
	}
	bind := func(p core.Pod) *core.Pod {
		p.Name, p.Namespace = w.Name, w.Namespace
		p.Labels = map[string]string{"workflows.argoproj.io/workflow": w.Name}
		p.Annotations["workflows.argoproj.io/node-id"] = n.ID
		p.Annotations["workflows.argoproj.io/node-name"] = n.Name
		p.OwnerReferences = []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}
		return &p
	}
	first, final := bind(f.KnownLimit.FirstPod), bind(f.KnownLimit.ReplacementPod)
	if tc.change == "observed-replacement" {
		initial := w.DeepCopy()
		initial.Status.Phase = wf.WorkflowRunning
		pending := n
		pending.Phase, pending.FinishedAt, pending.Outputs = wf.NodePending, meta.Time{}, nil
		initial.Status.Nodes[n.ID] = pending
		r, err := s.Run(t.Context(), w.Annotations["oberth.ci/run-id"])
		compositionOK(t, err)
		observed, err := argojob.Project(t.Context(), argojob.Projection{Plan: r.Admission.Plan, Workflow: initial, Pods: []*core.Pod{first}})
		compositionOK(t, err)
		if len(observed.Nodes) != 1 || observed.Nodes[0].PodUID != string(first.UID) {
			t.Fatal("initial Pod was not retained", observed.Nodes)
		}
		seq, err := s.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: r.ID, Nodes: 1})
		compositionOK(t, err)
		compositionOK(t, s.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: r.ID, Sequence: seq, Nodes: observed.Nodes}))
	}
	return []*core.Pod{final}
}

func assertUnrecordedReplacement(t *testing.T, f restartLimitCapture) {
	t.Helper()
	s := f.KnownLimit
	if f.Phase != wf.WorkflowSucceeded || len(f.Nodes) != 1 {
		t.Fatal("known-limit capture lost final success", f.WorkflowStatus)
	}
	var final wf.NodeStatus
	for _, n := range f.Nodes {
		final = n
	}
	if final.Phase != wf.NodeSucceeded || final.FailedPodRestarts != 0 {
		t.Fatal("capture lost zero-counter success", final)
	}
	for _, n := range []wf.NodeStatus{s.Initial, s.Unobserved} {
		if n.ID != final.ID || n.Phase != wf.NodePending || n.FailedPodRestarts != 0 {
			t.Fatal("capture lost unobserved execution window", n)
		}
	}
}

func assertCapturedReplacementPods(t *testing.T, f restartLimitCapture) {
	t.Helper()
	s := f.KnownLimit
	a, b := s.FirstPod, s.ReplacementPod
	if a.UID == "" || b.UID == "" || a.UID == b.UID || a.Name != b.Name || b.Status.Phase != core.PodSucceeded {
		t.Fatal("capture lost same-node Pod replacement", a.ObjectMeta, b.ObjectMeta)
	}
	for _, p := range []core.Pod{a, b} {
		if p.Annotations["workflows.argoproj.io/node-id"] != s.Initial.ID {
			t.Fatal("capture lost Pod/node binding", p.ObjectMeta)
		}
	}
	for _, c := range a.Status.ContainerStatuses {
		if c.Name == "main" && c.State.Running != nil {
			return
		}
	}
	t.Fatal("capture lost unobserved running main container")
}

func assertLostRestartWrite(t *testing.T, f restartLimitCapture) {
	t.Helper()
	s := f.KnownLimit
	if s.Attempted == nil || s.Recovered == nil {
		t.Fatal("lost-write capture is incomplete")
	}
	if s.Attempted.ID != s.Initial.ID || s.Attempted.FailedPodRestarts != 1 || s.Attempted.Phase != wf.NodePending {
		t.Fatal("native restart intent missing", s.Attempted)
	}
	if s.Recovered.ID != s.Initial.ID || s.Recovered.FailedPodRestarts != 0 || s.Recovered.Phase != wf.NodePending {
		t.Fatal("capture lost durable zero-counter recovery", s.Recovered)
	}
	if s.DeleteUID != string(s.FirstPod.UID) {
		t.Fatal("capture lost UID-fenced deletion", s.DeleteUID)
	}
}
