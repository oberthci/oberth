package stepmodel_test

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestHoldEndingUsesCurrentVocabulary(t *testing.T) {
	for _, reason := range []string{"notice window", "assist window", "native deadline", "4h hold cap", "cancelled", "hold expired", "hold released", "interrupted"} {
		if !(stepmodel.FailureFact{Kind: "Hold", Reason: reason}).IsHoldEnding() {
			t.Error("hold ending rejected", reason)
		}
		if (stepmodel.FailureFact{Kind: "Pod", Reason: reason}).IsHoldEnding() {
			t.Error("non-hold accepted", reason)
		}
	}
	if (stepmodel.FailureFact{Kind: "Hold", Reason: "workflow deadline"}).IsHoldEnding() {
		t.Fatal("stale workflow deadline remains a hold ending")
	}
}
