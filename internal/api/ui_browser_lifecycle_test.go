//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestUIBrowserShutdown(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is unavailable")
	}
	out, err := exec.CommandContext(t.Context(), node, "--test", "../../hack/webui/cdp-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("browser shutdown: %v\n%s", err, out)
	}
}
