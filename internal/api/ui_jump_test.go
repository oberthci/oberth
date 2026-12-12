//go:build !ci_go

package api_test

import (
	"os/exec"
	"testing"
)

func TestReviewBareIssueJumpEveryPage(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node unavailable")
	}
	out, err := exec.CommandContext(t.Context(), "node", "--test", "../../hack/webui/bare-jump-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("issue #2250 bare-number navigation: %v\n%s", err, out)
	}
}
