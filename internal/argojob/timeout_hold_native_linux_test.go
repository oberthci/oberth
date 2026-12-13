package argojob

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestTimeoutHoldNativeProcess(t *testing.T) {
	if os.Getenv("OBERTH_HOLD_TEST_ROLE") != "timeout-hold" {
		return
	}
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	f := newTimeoutHoldFixture(t, quiesceHoldProcesses)
	f.timeout(t)
	f.resume(t)
}

func TestTimeoutHoldUsesNativeSweep(t *testing.T) {
	cmd := namespaceCommand(t, "timeout-hold")
	cmd.Args[1] = "-test.run=^TestTimeoutHoldNativeProcess$"
	if output, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			testwait.NamespaceUnavailable(t, err)
		}
		t.Fatal(string(output), err)
	}
}
