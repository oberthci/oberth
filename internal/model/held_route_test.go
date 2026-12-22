package model_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldRepairRouteRequiresHelperReply(t *testing.T) {
	for _, generation := range []int64{-1, 0, 1} {
		for _, patchOnly := range []bool{false, true} {
			h := model.HeldNotice{Generation: generation, PatchOnly: patchOnly}
			got := h.HoldRepairRoute()
			want := ""
			if generation > 0 {
				want = "exec, then resume; edits under .oberth/ cannot be resumed"
				if patchOnly {
					want = "patch-only: resume with a patch; edits under .oberth/ cannot be resumed"
				}
			}
			if got != want || len(got) > 80 || strings.ContainsAny(got, "\r\n") {
				t.Fatalf("generation=%d patch-only=%t: route=%q want %q", generation, patchOnly, got, want)
			}
		}
	}
}
