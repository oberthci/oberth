package testwait

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestNamespaceSkipProcess(t *testing.T) {
	cause := os.Getenv("OBERTH_HOLD_TEST_NAMESPACE_UNAVAILABLE")
	if cause == "" {
		return
	}
	var err error = syscall.EPERM
	switch cause {
	case "enosys":
		err = syscall.ENOSYS
	case "missing":
		err = syscall.ENOENT
	case "other":
		err = errors.New("unrelated launch failure")
	}
	NamespaceUnavailable(t, fmt.Errorf("fixture: namespace launch: %w", err))
}

func TestNamespaceSkipPolicy(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		required, cause string
		skip            bool
	}{
		{"0", "eperm", true}, {"0", "enosys", true},
		{"0", "missing", false}, {"0", "other", false},
		{"1", "eperm", false}, {"1", "enosys", false},
		{"1", "missing", false}, {"1", "other", false},
	} {
		command := exec.CommandContext(t.Context(), self, "-test.v", "-test.run=^TestNamespaceSkipProcess$")
		command.Env = append(os.Environ(), "OBERTH_REQUIRE_HOLD_NAMESPACES="+item.required, "OBERTH_HOLD_TEST_NAMESPACE_UNAVAILABLE="+item.cause)
		output, err := command.CombinedOutput()
		skipped := strings.Contains(string(output), "--- SKIP: TestNamespaceSkipProcess")
		if item.skip {
			if err != nil || !skipped || !strings.Contains(string(output), "fixture: namespace launch") || !strings.Contains(string(output), "isolation proof: MISSING:") {
				t.Fatal("namespace refusal was not reported", item, err, string(output))
			}
		} else if err == nil || skipped || !strings.Contains(string(output), "--- FAIL: TestNamespaceSkipProcess") {
			t.Fatal("required or unrelated launch error skipped", item, err, string(output))
		}
	}
}
