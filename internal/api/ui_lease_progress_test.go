//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestUILeaseFeedsShippedInProgress(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	out, err := exec.CommandContext(t.Context(), node, "../../hack/webui/lease-progress-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("lease view integration: %v\n%s", err, out)
	}
}
