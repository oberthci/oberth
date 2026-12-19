package gitcache

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOwnedCommandReapsDetachedChild(t *testing.T) {
	for _, mode := range []string{"exited", "running"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command("python3", "-c", detachedChild, mode)
			configureOwnedCommand(cmd)
			var output bytes.Buffer
			cmd.Stdout = &output
			if err := runOwned(t.Context(), cmd); err != nil {
				t.Fatal(err)
			}
			var pid int
			if _, err := fmt.Fscan(&output, &pid); err != nil {
				t.Fatal(err)
			}
			if err := unix.Kill(pid, 0); !errors.Is(err, unix.ESRCH) {
				// Clean up the orphan when exercising the old implementation.
				if waitErr := unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil); waitErr == nil {
					_ = unix.Kill(pid, unix.SIGKILL)
					_, _ = unix.Wait4(pid, nil, 0, nil)
				}
				t.Fatalf("detached child %d still exists after runOwned: %v", pid, err)
			}
		})
	}
}

func TestOwnedCommandKeepsSignalExit(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "kill -PIPE $$")
	configureOwnedCommand(cmd)
	err := runOwned(t.Context(), cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != unix.SIGPIPE {
		t.Fatalf("runOwned lost the SIGPIPE exit status: %v", err)
	}
}

// For the exited case WNOWAIT leaves a zombie for the leader to orphan.
// For the running case a pipe confirms the child has started its session.
const detachedChild = `
import os, signal, sys
running = sys.argv[1] == "running"
r, w = os.pipe()
pid = os.fork()
if pid == 0:
    os.setsid()
    if running:
        os.write(w, b"1")
        os.close(1)
        signal.pause()
    os._exit(0)
os.close(w)
if running:
    if os.read(r, 1) != b"1":
        raise SystemExit("child could not detach")
else:
    status = os.waitid(os.P_PID, pid, os.WEXITED | os.WNOWAIT)
    if status.si_code != os.CLD_EXITED or status.si_status != 0:
        raise SystemExit("child could not detach")
print(pid, flush=True)
`
