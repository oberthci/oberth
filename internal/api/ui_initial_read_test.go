package api_test

import (
	"os/exec"
	"testing"
)

func TestUIInitialReadFailures(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	if out, err := exec.CommandContext(t.Context(), node, "--test", "../../hack/webui/initial-read-unit.mjs").CombinedOutput(); err != nil {
		t.Fatalf("initial page reads: %v\n%s", err, out)
	}
}
