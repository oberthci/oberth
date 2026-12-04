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
		// Go 1.26.10 make static (lint, guards, parity) peaked at 712392 KiB
		// with du -sk sampled every 0.1 s on the same GOTMPDIR; retain 2.5x.
		minimum := resource.NewQuantity(5*712392*1024/2, resource.BinarySI)
		if volume.EmptyDir.SizeLimit.Cmp(*minimum) < 0 {
			t.Fatal("lint scratch lacks 2.5x measured static headroom", volume.EmptyDir.SizeLimit)
		}
		return
	}
	t.Fatal("lint scratch volume missing")
}
