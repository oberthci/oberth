//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestUIRecoveryReadsCurrentScreenOnce(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	out, err := exec.CommandContext(t.Context(), node, "../../hack/webui/recovery-read-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("recovery read: %v\n%s", err, out)
	}
}
