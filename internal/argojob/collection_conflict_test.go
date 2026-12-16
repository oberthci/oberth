package argojob_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
)

func TestCollectionRechecksFinalizersAfterNativeConflict(t *testing.T) {
	t.Parallel()
	db, f, b, _ := collectionFixture(t)
	e := newTestExecutor(t, argojob.Config{Runs: db, Workflows: f, Pods: &fake.Pods{}})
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
