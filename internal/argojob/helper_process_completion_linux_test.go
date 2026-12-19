package argojob

import (
	"errors"
	"github.com/oberthci/oberth/internal/testwait"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Run the production sweep only in a private PID namespace. A detached child
// survives the inspection's group cleanup, so resume must stop it itself.
func TestHoldExecCompletionProcess(t *testing.T) {
	if os.Getenv("OBERTH_HOLD_TEST_ROLE") != "exec-completion" {
		return
	}
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	for _, detached := range []bool{false, true} {
		t.Run(strconv.FormatBool(detached), func(t *testing.T) {
			checkHoldExecCompletion(t, detached, false)
		})
	}
	t.Run("source inspection", func(t *testing.T) {
		checkHoldExecCompletion(t, true, true)
	})
}

func checkHoldExecCompletion(t *testing.T, detached, source bool) {
	t.Helper()
	r, _ := testHoldRuntime(t)
	r.quiesce = quiesceHoldProcesses
	if source {
		r.quiesceInspect, r.sourceRoot = quiesceHoldInspection, t.TempDir()
		env := r.env
		r.env = func(key string) string {
			if key == "OBERTH_HOLD_SOURCE" {
				return "1"
			}
			return env(key)
		}
	}
	_, path := startTestHoldOwner(t, r)
	command := "exit 0"
	pidFile := filepath.Join(t.TempDir(), "pid")
	if detached {
		// setsid's child records readiness after detaching; its streams
		// cannot keep an otherwise completed inspection open.
		command = `setsid sh -c 'echo $$ > "$1"; exec sleep 60' sh "$1" </dev/null >/dev/null 2>&1 & while [ ! -s "$1" ]; do :; done`
	}
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", command, "sh", pidFile}})
	if frame := finalHold(t, next); frame.Type != "exit" || frame.Code != 0 {
		t.Fatal("exec did not finish", frame)
	}
	if !source {
		_, next = sendHold(t, path, fixRequest(1, "resume"))
		if frame := finalHold(t, next); frame.Type != "rerunning" {
			t.Fatal("completed exec blocked resume", frame)
		}
	}
	if detached {
		body, err := os.ReadFile(pidFile)
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(body)))
		if err != nil || parseErr != nil || pid <= 1 {
			t.Fatal("detached process identity missing", string(body), err, parseErr)
		}
		waitHoldProcessExit(t, pid)
	}
}

func TestHoldExecCompletionUsesNativeSweep(t *testing.T) {
	cmd := namespaceCommand(t, "exec-completion")
	cmd.Args[1] = "-test.run=^TestHoldExecCompletionProcess$"
	if output, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			testwait.NamespaceUnavailable(t, err)
		}
		t.Fatal(string(output), err)
	}
}
