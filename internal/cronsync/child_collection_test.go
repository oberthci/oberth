package cronsync_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/nativebinding"
)

func TestNativeScheduledChildCarriesRecordFinalizer(t *testing.T) {
	f := newFixture(t)
	child := f.child()
	parent := f.object(f.repo, "nightly")
	metadata := parent.Spec.WorkflowMetadata
	for key, value := range metadata.Labels {
		if child.Labels[key] != value {
			t.Fatal("CronWorkflow conversion lost label", key)
		}
	}
	for key, value := range metadata.Annotations {
		if child.Annotations[key] != value {
			t.Fatal("CronWorkflow conversion lost annotation", key)
		}
	}
	if child.Status.Phase != "" || child.Labels[nativebinding.RunLabel] != "" {
		t.Fatal("fixture did not precede workflow controller initialization")
	}
	if !slices.Contains(child.Finalizers, nativebinding.RecordFinalizer) {
		t.Fatal("native schedule child can be deleted before its run record is durable", child.Finalizers)
	}
}
