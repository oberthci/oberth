package argojob_test

import (
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
)

func TestCollectionRechecksFinalizersAfterNativeConflict(t *testing.T) {
	t.Parallel()
	e, f, b := submitted(t)
	f.Object.Status.Phase = wf.WorkflowSucceeded
	f.BeforePatch = func() {
		f.BeforePatch = nil
		f.Object.ResourceVersion = "2"
		f.Object.Finalizers = append(f.Object.Finalizers, "another.ci/owner")
	}
	if err := argojob.ReleaseCollected(e, t.Context(), b, f.Object.DeepCopy()); err != nil {
		t.Fatal("native version conflict escaped collection", err)
	}
	if f.Patches != 2 || !slices.Equal(f.Object.Finalizers, []string{"another.ci/owner"}) {
		t.Fatal("cleanup lost a concurrent owner's finalizer", f.Patches, f.Object.Finalizers)
	}
}
