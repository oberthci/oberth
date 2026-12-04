package main

import (
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestLintTemporaryVolumeHasMeasuredBudget(t *testing.T) {
	workflow, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	step := workflow.GetTemplateByName("lint-and-guards-pass")
	for _, volume := range step.Volumes {
		if volume.Name != "lint-tmp" {
			continue
		}
		if volume.EmptyDir == nil || volume.EmptyDir.SizeLimit == nil {
			t.Fatal("lint scratch is unbounded")
		}
		// Local make lint peaked at 424864 KiB; retain at least twice that space.
		minimum := resource.NewQuantity(2*424864*1024, resource.BinarySI)
		if volume.EmptyDir.SizeLimit.Cmp(*minimum) < 0 {
			t.Fatal("lint scratch lacks 2x measured headroom", volume.EmptyDir.SizeLimit)
		}
		return
	}
	t.Fatal("lint scratch volume missing")
}
