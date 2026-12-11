package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"strings"
	"testing"
)

func TestHoldAbandonOtherRequiresShortReason(t *testing.T) {
	for _, reason := range []string{"", " ", strings.Repeat("x", 41), "needs a source change"} {
		f := heldFixture(t)
		_, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "other", Reason: reason})
		if (err == nil) != (reason == "needs a source change") {
			t.Fatalf("reason %q accepted=%v", reason, err == nil)
		}
	}
}
