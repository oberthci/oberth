package argojob_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

func TestScheduledChildMissingRunLabelRecovers(t *testing.T) {
	for _, phase := range []wf.WorkflowPhase{wf.WorkflowPending, wf.WorkflowRunning} {
		t.Run(string(phase), func(t *testing.T) {
			f := newChildFixture(t)
			f.child.Status.Phase = phase
			c := f.executorConfig()
			native := c.Workflows.(*nativefake.Workflows)
			e := newTestExecutor(t, c)
			compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
			proof, err := f.s.ChildProof(t.Context(), f.child.Name)
			compositionOK(t, err)
			// Reopen the real durable store and reconstruct the executor. A running
			// child can already have a Pod when the upgraded server first sees it.
			compositionOK(t, f.s.Close())
			f.s, err = store.Open(t.Context(), f.path, store.DefaultOptions(compositionClock))
			compositionOK(t, err)
			defer func() { compositionOK(t, f.s.Close()) }()
			c.Runs, c.ChildRuns, c.Progress = f.s, f.s, f.s
			e = newTestExecutor(t, c)
			before := f.child.DeepCopy()
			compositionOK(t, e.RecoverChildrenForTest(t.Context()))
			e.ProcessForTest(t.Context(), f.child.Name)
			if native.Object.Labels[nativebinding.RunLabel] != f.child.Name {
				t.Fatal("startup observation did not repair the waiting child")
			}
			got, err := e.Adopt(t.Context(), proof.Run)
			compositionOK(t, err)
			if got.Labels[nativebinding.RunLabel] != got.Name || native.Object.Labels[nativebinding.RunLabel] != got.Name || native.Patches != 1 {
				t.Fatal("waiting child did not regain its native run label", got.Labels, native.Patches)
			}
			expected := before.DeepCopy()
			expected.Labels[nativebinding.RunLabel] = expected.Name
			wantJSON, err := json.Marshal(expected)
			compositionOK(t, err)
			gotJSON, err := json.Marshal(got)
			compositionOK(t, err)
			if !bytes.Equal(wantJSON, gotJSON) {
				t.Fatal("repair changed more than the run label")
			}
			// A stale informer must not cause another patch after the live repair.
			_, err = e.Adopt(t.Context(), proof.Run)
			compositionOK(t, err)
			if native.Patches != 1 || native.Posts != 0 {
				t.Fatal("repair was not idempotent", native.Patches, native.Posts)
			}
		})
	}
}

func TestScheduledChildLabelRepairRefusesForeignLiveObject(t *testing.T) {
	for name, change := range map[string]func(*wf.Workflow){
		"uid":       func(w *wf.Workflow) { w.UID = "replacement" },
		"owner":     func(w *wf.Workflow) { w.OwnerReferences[0].UID = "foreign" },
		"run":       func(w *wf.Workflow) { w.Labels[nativebinding.RunLabel] = "forged" },
		"spec":      func(w *wf.Workflow) { w.Spec.Templates[0].Container.Command = []string{"false"} },
		"tier":      func(w *wf.Workflow) { w.Labels[nativebinding.TierLabel] = "release" },
		"admission": func(w *wf.Workflow) { w.Annotations[nativebinding.AdmissionAnnotation] = "forged" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newChildFixture(t)
			c := f.executorConfig()
			e := newTestExecutor(t, c)
			compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
			proof, err := f.s.ChildProof(t.Context(), f.child.Name)
			compositionOK(t, err)
			native := c.Workflows.(*nativefake.Workflows)
			native.Object = f.child.DeepCopy()
			change(native.Object)
			if _, err = e.Adopt(t.Context(), proof.Run); err == nil {
				t.Fatal("foreign live object accepted through stale cache")
			}
			if native.Patches != 0 {
				t.Fatal("foreign object received metadata", native.Patches)
			}
		})
	}
}

func TestScheduledChildLabelRepairTestsUIDAndVersion(t *testing.T) {
	for _, field := range []string{"uid", "version"} {
		t.Run(field, func(t *testing.T) {
			f := newChildFixture(t)
			c := f.executorConfig()
			e := newTestExecutor(t, c)
			compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
			proof, err := f.s.ChildProof(t.Context(), f.child.Name)
			compositionOK(t, err)
			native := c.Workflows.(*nativefake.Workflows)
			native.Object = f.child.DeepCopy()
			native.BeforePatch = func() {
				if field == "uid" {
					native.Object.UID = "replacement"
				} else {
					native.Object.ResourceVersion = "2"
				}
			}
			if _, err = e.Adopt(t.Context(), proof.Run); err == nil || publicerr.Permanent(err) {
				t.Fatal("concurrent replacement/update did not defer repair", err)
			}
			if native.Object.Labels[nativebinding.RunLabel] != "" {
				t.Fatal("patch crossed its precondition")
			}
			native.BeforePatch = nil
			if field == "version" {
				_, err = e.Adopt(t.Context(), proof.Run)
				compositionOK(t, err)
				if native.Object.Labels[nativebinding.RunLabel] != f.child.Name {
					t.Fatal("next notice did not repair changed version")
				}
			}
		})
	}
}

func TestScheduledChildDeliveryWaitsForRunLabel(t *testing.T) {
	f := newChildFixture(t)
	f.child.Status.Phase = wf.WorkflowRunning
	n := nativeNode("one", ".build", wf.NodeRunning, 1)
	n.Name = f.child.Name + ".build"
	f.child.Status.Nodes = wf.Nodes{n.ID: n}
	pod := receiptPod(f.child, n, "secret")
	if receipt, err := argojob.DeliveryIdentity(f.child, pod); err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable || receipt.RunID != "" {
		t.Fatal("unlabelled scheduled delivery was not retryable without granting identity", receipt, err)
	}
	c := f.executorConfig()
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
	proof, err := f.s.ChildProof(t.Context(), f.child.Name)
	compositionOK(t, err)
	live, err := e.Adopt(t.Context(), proof.Run)
	compositionOK(t, err)
	receipt, err := argojob.DeliveryIdentity(live, pod)
	compositionOK(t, err)
	if receipt.RunID != live.Name || receipt.PodUID != string(pod.UID) {
		t.Fatal("repair did not enable the same Pod's delivery", receipt)
	}
	for name, change := range map[string]func(*wf.Workflow, *core.Pod){
		"foreign_pod":  func(_ *wf.Workflow, p *core.Pod) { p.OwnerReferences[0].UID = "foreign" },
		"ordinary":     func(w *wf.Workflow, _ *core.Pod) { delete(w.Labels, nativebinding.NativeCronLabel) },
		"forged_label": func(w *wf.Workflow, _ *core.Pod) { w.Labels[nativebinding.RunLabel] = "forged" },
	} {
		t.Run(name, func(t *testing.T) {
			w, p := f.child.DeepCopy(), pod.DeepCopy()
			change(w, p)
			if _, err := argojob.DeliveryIdentity(w, p); err == nil || !publicerr.Permanent(err) {
				t.Fatal("invalid identity deferred or accepted", err)
			}
		})
	}
	// An absent node remains retryable after the metadata has been completed.
	live.Status.Nodes = nil
	if _, err := argojob.DeliveryIdentity(live, pod); !errors.Is(err, argojob.ErrDeliveryNodePending) {
		t.Fatal("node persistence race changed", err)
	}
}

func TestScheduledChildLabelRepairNeedsDurableProof(t *testing.T) {
	f := newChildFixture(t)
	c := f.executorConfig()
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
	proof, err := f.s.ChildProof(t.Context(), f.child.Name)
	compositionOK(t, err)
	c.ChildRuns = hiddenChildProof{f.s}
	e = newTestExecutor(t, c)
	if _, err := e.Adopt(t.Context(), proof.Run); err == nil {
		t.Fatal("uncommitted child proof granted metadata")
	}
	if c.Workflows.(*nativefake.Workflows).Patches != 0 {
		t.Fatal("unproven object received metadata")
	}
}

func TestScheduledChildWaitingBeforeFirstObservationRecovers(t *testing.T) {
	f := newChildFixture(t)
	f.child.Status.Phase = wf.WorkflowPending
	c := f.executorConfig()
	e := newTestExecutor(t, c)
	// The initial informer list includes engine=argo even without a run label.
	e.ProcessForTest(t.Context(), f.child.Name)
	e.ProcessForTest(t.Context(), f.child.Name)
	native := c.Workflows.(*nativefake.Workflows)
	if native.Object.Labels[nativebinding.RunLabel] != f.child.Name || native.Patches != 1 || native.Posts != 0 {
		t.Fatal("initial child notice did not recover existing waiting child")
	}
	_, err := f.s.ChildProof(t.Context(), f.child.Name)
	compositionOK(t, err)
}
