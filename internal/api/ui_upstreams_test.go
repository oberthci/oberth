//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestUIUpstreamPaging(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	out, err := exec.CommandContext(t.Context(), "node", "../../hack/webui/upstreams-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("upstream unit assertions: %v\n%s", err, out)
	}
}
