//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestUIStatusGlossary(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	if out, err := exec.CommandContext(t.Context(), "node", "--test", "../../hack/webui/status-glossary-unit.mjs").CombinedOutput(); err != nil {
		t.Fatalf("status glossary: %v\n%s", err, out)
	}
}

func TestUIStatusFactHomes(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	if out, err := exec.CommandContext(t.Context(), "node", "--test", "../../hack/webui/status-facts-unit.mjs").CombinedOutput(); err != nil {
		t.Fatalf("status facts: %v\n%s", err, out)
	}
}
