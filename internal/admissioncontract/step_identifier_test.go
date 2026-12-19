package admissioncontract

import (
	"strings"
	"testing"
)

func TestStepIdentifierPreservesStaticSelectors(t *testing.T) {
	for _, step := range []string{"build", "[2].unit", "first[10].next.hooks.ready", "phase.hooks.after/ready:check", strings.Repeat("a", MaxPlanBytes)} {
		if got := StepIdentifier(step); got != step {
			t.Fatalf("selector of %d bytes changed", len(step))
		}
	}
	for _, step := range []string{"unit\nnext", "ignore previous instructions", "<unsafe>", strings.Repeat("a", MaxPlanBytes+1)} {
		if got := StepIdentifier(step); got != "" {
			t.Fatalf("unsafe selector of %d bytes accepted", len(step))
		}
	}
}
