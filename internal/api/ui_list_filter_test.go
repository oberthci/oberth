//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestListFilterMatchingAndLifecycle(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node unavailable")
	}
	out, err := exec.CommandContext(t.Context(), "node", "--test", "../../hack/webui/list-filter-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("list filter: %v\n%s", err, out)
	}
}
