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

	"github.com/oberthci/oberth/internal/testwait"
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

// The supervisor refuses a /proc of another PID namespace, so its cleanup fails
// for real when the server runs in a private namespace with the old mount.
func TestSupervisorReportsGitExitWithCleanupFailure(t *testing.T) {
	const role = "OBERTH_TEST_FOREIGN_PROC"
	if os.Getenv(role) == "1" {
		checkForeignProcCleanup(t)
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.timeout=30s")
	cmd.Env = append(os.Environ(), role+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{HostID: os.Getgid(), Size: 1}},
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			testwait.NamespaceUnavailable(t, err)
		}
		t.Fatal(string(output), err)
	}
}

func checkForeignProcCleanup(t *testing.T) {
	t.Helper()
	cmd := exec.Command("python3", "-c", detachedChild+"raise SystemExit(7)\n", "running")
	configureOwnedCommand(cmd)
	err := runOwned(t.Context(), cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("cleanup failure hid the Git exit: %v", err)
	}
	var supervisor *gitSupervisorError
	if !errors.As(err, &supervisor) || !strings.Contains(supervisor.Error(), "cleanup: git supervisor proc PID namespace mismatch") {
		t.Fatalf("cleanup failure lost: %v", err)
	}
}

// Runs the fixture command and encodes its status alongside a cleanup error.
func failSupervisorCleanup(t *testing.T, script string, cleanupErr error) (*os.ProcessState, string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatal(err)
	}
	want := cmd.ProcessState.Sys().(syscall.WaitStatus)
	var report bytes.Buffer
	if got := supervisorExitStatus(&report, &want, cleanupErr); got != want {
		t.Fatalf("cleanup hid Git status %v: got %v", want, got)
	}
	return cmd.ProcessState, report.String()
}
