package argojob

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/testwait"
)

// Run the production sweep only in a private PID namespace. A detached child
// survives the inspection's group cleanup, so resume must stop it itself.
func TestHoldExecCompletionProcess(t *testing.T) {
	switch os.Getenv("OBERTH_HOLD_TEST_ROLE") {
	case "exec-completion":
		holdExecCompletionInit(t)
		return
	case "exec-completion-owner":
	default:
		return
	}
	for _, detached := range []bool{false, true} {
		t.Run(strconv.FormatBool(detached), func(t *testing.T) {
			checkHoldExecCompletion(t, detached, false, false)
		})
	}
	t.Run("source inspection", func(t *testing.T) {
		checkHoldExecCompletion(t, true, true, false)
	})
	t.Run("source rollback", func(t *testing.T) { checkHoldExecCompletion(t, true, true, true) })
}

// A step container's PID 1 is Argo's emissary, not the hold helper, so a
// detached child of an exec is reparented past the helper to that process.
func holdExecCompletionInit(t *testing.T) {
	t.Helper()
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	owner := exec.CommandContext(t.Context(), os.Args[0], os.Args[1:]...)
	owner.Env = append(os.Environ(), "OBERTH_HOLD_TEST_ROLE=exec-completion-owner")
	if output, err := owner.CombinedOutput(); err != nil {
		t.Fatal(string(output), err)
	}
}

func checkHoldExecCompletion(t *testing.T, detached, source, dirty bool) {
	t.Helper()
	r, _ := testHoldRuntime(t)
	r.quiesce = quiesceHoldProcesses
	if source {
		r.inspectCleanup, r.sourceRoot = prepareHoldInspection, t.TempDir()
		env := r.env
		r.env = func(key string) string {
			if key == "OBERTH_HOLD_SOURCE" {
				return "1"
			}
			return env(key)
		}
	}
	_, path := startTestHoldOwner(t, r)
	var earlier *exec.Cmd
	trigger, workerPID := filepath.Join(t.TempDir(), "start"), filepath.Join(t.TempDir(), "worker")
	if source {
		earlier = startEarlierHoldProcess(t, trigger, workerPID)
	}
	command := "exit 0"
	pidFile := filepath.Join(t.TempDir(), "pid")
	if detached {
		// setsid's child records readiness after detaching; its streams
		// cannot keep an otherwise completed inspection open.
		command = `setsid sh -c 'echo $$ > "$1"; exec sleep 60' sh "$1" </dev/null >/dev/null 2>&1 & while [ ! -s "$1" ]; do :; done`
	}
	if dirty {
		command += `; : > "$3"; while [ ! -s "$4" ]; do :; done; mkdir "$2/.git"; printf changed > "$2/.git/config"`
	}
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", command, "sh", pidFile, r.sourceRoot, trigger, workerPID}})
	checkInspectionCompletionFrame(t, finalHold(t, next), r.sourceRoot, dirty)
	if source {
		assertHoldProcessAlive(t, earlier.Process.Pid)
		if dirty {
			assertHoldProcessAlive(t, inspectionPID(t, workerPID))
		}
	}
	if !source {
		_, next = sendHold(t, path, fixRequest(1, "resume"))
		if frame := finalHold(t, next); frame.Type != "rerunning" {
			t.Fatal("completed exec blocked resume", frame)
		}
	}
	if detached {
		checkDetachedInspection(t, path, pidFile, source && !dirty)
	}
}

func startEarlierHoldProcess(t *testing.T, trigger, pidFile string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sh", "-c", `while [ ! -f "$1" ]; do sleep .01; done; sleep 60 & echo $! > "$2"; wait`, "sh", trigger, pidFile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func checkInspectionCompletionFrame(t *testing.T, frame holdFrame, root string, dirty bool) {
	t.Helper()
	if !dirty {
		if frame.Type != "exit" || frame.Code != 0 {
			t.Fatal("exec did not finish", frame)
		}
		return
	}
	if frame.Refusal != model.HoldGitChangesUndone {
		t.Fatal("Git change was not undone", frame)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatal("Git metadata survived rollback", err)
	}
}

func checkDetachedInspection(t *testing.T, path, pidFile string, survives bool) {
	t.Helper()
	pid := inspectionPID(t, pidFile)
	if survives {
		assertHoldProcessAlive(t, pid)
		_, capture := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "capture", Op: "capture"})
		if frame := finalHold(t, capture); frame.Type != "exit" {
			t.Fatal("capture failed", frame)
		}
	}
	waitHoldProcessExit(t, pid)
}

func inspectionPID(t *testing.T, path string) int {
	t.Helper()
	body, err := os.ReadFile(path)
	pid, parseErr := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || parseErr != nil || pid <= 1 {
		t.Fatal("process identity missing", string(body), err, parseErr)
	}
	return pid
}

func assertHoldProcessAlive(t *testing.T, pid int) {
	t.Helper()
	proc, err := holdProcessTable()
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	record, err := holdProcessStat(proc, pid)
	if err != nil || record.state == "Z" || record.state == "X" {
		t.Fatal("unrelated process stopped", pid, record, err)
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
