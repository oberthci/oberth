package gitcache

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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

func TestOwnedCommandReportsGitStartFailure(t *testing.T) {
	cmd := exec.Command(t.TempDir() + "/missing-git")
	configureOwnedCommand(cmd)
	err := runOwned(t.Context(), cmd)
	var exit *exec.ExitError
	if err == nil || errors.As(err, &exit) {
		t.Fatalf("Git start failure was reported as a Git exit: %v", err)
	}
}

func TestOwnedCommandKeepsGitStatusOnCleanupFailure(t *testing.T) {
	for _, script := range []string{"exit 0", "exit 7", "kill -PIPE $$"} {
		t.Run(script, func(t *testing.T) {
			cleanupErr := errors.New("cleanup failed")
			state, report := failSupervisorCleanup(t, script, cleanupErr)
			var waitErr error
			if !state.Success() {
				waitErr = &exec.ExitError{ProcessState: state}
			}
			err := supervisorFailure(waitErr, report)
			var supervisor *gitSupervisorError
			if !errors.As(err, &supervisor) || !strings.Contains(supervisor.Error(), cleanupErr.Error()) {
				t.Fatalf("cleanup failure lost: %v", err)
			}
			if waitErr != nil && !errors.Is(err, waitErr) {
				t.Fatalf("Git exit lost: %v", err)
			}
			if !(receiveCompletion{err: err, gate: &receiveGate{}}).refused() {
				t.Fatal("receive ignored supervisor failure")
			}
		})
	}
}

// Runs the script as the supervised Git with a cleanup that fails, and returns
// its state with what the supervisor reports to the server.
func failSupervisorCleanup(t *testing.T, script string, cleanupErr error) (*os.ProcessState, string) {
	t.Helper()
	control, cancel, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = control.Close(); _ = cancel.Close() }()
	cmd := exec.Command("/bin/sh", "-c", script)
	configureOwnedCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	status, err := waitSupervisedGit(cmd, control, func() error { return cleanupErr })
	if !errors.Is(err, cleanupErr) || status == nil {
		t.Fatalf("cleanup hid Git status: %v, %v", status, err)
	}
	want := cmd.ProcessState.Sys().(syscall.WaitStatus)
	var report bytes.Buffer
	if got := supervisorExitStatus(&report, status, err); got != want {
		t.Fatalf("cleanup hid Git status %v: got %v", want, got)
	}
	return cmd.ProcessState, report.String()
}
