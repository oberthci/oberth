package argojob

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type collectedTTLPatch struct {
	Workflows
	bodies [][]byte
}

func (n *collectedTTLPatch) Patch(ctx context.Context, p PatchRequest) (*wf.Workflow, error) {
	n.bodies = append(n.bodies, slices.Clone(p.Body))
	return n.Workflows.Patch(ctx, p)
}

func TestCancelledCollectionTTLIsAtomicAndOverridesAuthoredPolicy(t *testing.T) {
	for _, absent := range []bool{false, true} {
		t.Run(map[bool]string{false: "authored-policy", true: "missing-policy"}[absent], func(t *testing.T) {
			f := newDeadlineTrial(t, "")
			f.records.row.Status = stepmodel.RunCancelled
			w := collectionReplaySnapshot(t, f)
			w.Spec.Shutdown = "" // The durable verdict must decide even if Shutdown lost a race.
			w.Spec.TTLStrategy = &wf.TTLStrategy{SecondsAfterCompletion: new(int32(90000)), SecondsAfterFailure: new(int32(80000)), SecondsAfterSuccess: new(int32(70000))}
			if absent {
				w.Spec.TTLStrategy = nil
			}
			if _, err := f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			b := runBinding(f.records.row.Admission, f.records.row.RepositoryID, nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)})
			native := &collectedTTLPatch{Workflows: f.executor.config.Workflows}
			f.executor.config.Workflows = native
			f.executor.config.Progress = nil
			if err := f.executor.releaseCollected(t.Context(), b, w); err != nil {
				t.Fatal(err)
			}
			after, err := f.client.Get(t.Context(), w.Name, meta.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			want := &wf.TTLStrategy{SecondsAfterCompletion: new(int32(0))}
			if !reflect.DeepEqual(after.Spec.TTLStrategy, want) || slices.Contains(after.Finalizers, nativebinding.RecordFinalizer) || !slices.Contains(after.Finalizers, "another.ci/owner") {
				t.Fatal("cancelled release did not atomically shorten TTL and preserve other owners", after.Spec.TTLStrategy, after.Finalizers)
			}
			assertAtomicCancelledTTLPatch(t, native.bodies)
		})
	}
}

func assertAtomicCancelledTTLPatch(t *testing.T, bodies [][]byte) {
	t.Helper()
	if len(bodies) != 1 {
		t.Fatal("release was not one patch", len(bodies))
	}
	var operations []struct{ Op, Path string }
	if err := json.Unmarshal(bodies[0], &operations); err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, op := range operations {
		paths[op.Path] = true
	}
	for _, path := range []string{"/metadata/uid", "/metadata/resourceVersion", "/metadata/finalizers", "/spec/ttlStrategy"} {
		if !paths[path] {
			t.Fatal("atomic release patch omitted fence or TTL", path)
		}
	}
}

func TestCollectedTTLDoesNotChangeOtherVerdicts(t *testing.T) {
	for _, outcome := range []string{"failed", "timeout", "late-success"} {
		t.Run(outcome, func(t *testing.T) {
			f := newDeadlineTrial(t, "")
			f.records.row.Status = stepmodel.RunFailed
			w := collectionReplaySnapshot(t, f)
			w.Spec.Shutdown = wf.ShutdownStrategyTerminate
			w.Spec.TTLStrategy = &wf.TTLStrategy{SecondsAfterCompletion: new(int32(86400)), SecondsAfterFailure: new(int32(43200)), SecondsAfterSuccess: new(int32(300))}
			if outcome == "timeout" {
				w.Status.Phase = wf.WorkflowError
				w.Status.Message = "workflow deadline exceeded"
			}
			if outcome == "late-success" {
				f.records.row.Status = stepmodel.RunPassed
				w.Status.Phase = wf.WorkflowSucceeded
			}
			if _, err := f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			b := runBinding(f.records.row.Admission, f.records.row.RepositoryID, nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)})
			f.executor.config.Progress = nil
			if err := f.executor.releaseCollected(t.Context(), b, w); err != nil {
				t.Fatal(err)
			}
			after, err := f.client.Get(t.Context(), w.Name, meta.GetOptions{})
			if err != nil || !reflect.DeepEqual(after.Spec.TTLStrategy, w.Spec.TTLStrategy) {
				t.Fatal("non-cancelled retention changed", after, err)
			}
		})
	}
}

func TestCancelledTTLReadFailureRetainsArchiveGuard(t *testing.T) {
	f := newDeadlineTrial(t, "missing-run-record")
	w := collectionReplaySnapshot(t, f)
	b := runBinding(f.records.row.Admission, f.records.row.RepositoryID, nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)})
	if err := f.executor.releaseCollected(t.Context(), b, w); err == nil {
		t.Fatal("unreadable durable verdict released the archive guard")
	}
	after, err := f.client.Get(t.Context(), w.Name, meta.GetOptions{})
	if err != nil || !reflect.DeepEqual(after, w) {
		t.Fatal("unreadable verdict changed native retention", after, err)
	}
}
