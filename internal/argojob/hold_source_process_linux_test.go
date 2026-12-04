package argojob

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"k8s.io/utils/clock"
)

func TestHoldSourceProcess(t *testing.T) {
	if role := os.Getenv("OBERTH_HOLD_TEST_ROLE"); role == "survivor" || role == "hidden" {
		sourceProcessRefusal(t, role)
		return
	}
	role := os.Getenv("OBERTH_HOLD_TEST_ROLE")
	if role != "quiesce" && role != "leader-exit" {
		return
	}
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	for _, point := range []string{"capture", "rerun"} {
		t.Run(point, func(t *testing.T) {
			start := detachedSourceWriter
			if role == "leader-exit" {
				start = leaderExitSourceWriter
			}
			checkSourceWriter(t, point, start)
		})
	}
}

func detachedSourceWriter(t *testing.T, path string) (*exec.Cmd, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = read.Close(); _ = write.Close() })
	// A separate session defeats group cleanup. The pipe gates the write until
	// strictly after capture/admission, without relying on a scheduling delay.
	writer := exec.Command("sh", "-c", `printf 'ready\n'; read value <&3; printf 'unreviewed\n' > "$1"`, "sh", path)
	writer.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	writer.ExtraFiles = []*os.File{read}
	out, err := writer.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Process.Kill() })
	if _, err = bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	return writer, write
}

func checkSourceWriter(t *testing.T, point string, start func(*testing.T, string) (*exec.Cmd, *os.File)) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	o.runtime.quiesce = quiesceHoldProcesses
	if point == "rerun" {
		if _, err := o.patchValue(t.Context(), "capture"); err != nil {
			t.Fatal(err)
		}
	}
	writer, write := start(t, filepath.Join(root, "a"))
	if point == "capture" {
		if _, err := o.patchValue(t.Context(), "capture"); err != nil {
			t.Fatal(err)
		}
	} else {
		_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
		if frame.Type != "rerunning" && frame.Type != "refused" {
			t.Fatal(frame)
		}
	}
	_, _ = write.WriteString("go\n")
	_ = writer.Wait()
	body, err := os.ReadFile(filepath.Join(root, "a"))
	if err != nil || string(body) != "C a\n" {
		t.Fatal("detached writer survived source guard", string(body), err)
	}
}

func sourceProcessRefusal(t *testing.T, role string) {
	t.Helper()
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	if role == "hidden" {
		spoofProc(t)
	} else {
		child := exec.Command("sleep", "60")
		child.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 1, Gid: 1, NoSetGroups: true}}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		// PID 1's exit tears down this private namespace, including the child.
		if err := syscall.Setuid(2); err != nil {
			t.Fatal(err)
		}
	}
	timer := clock.RealClock{}
	started := timer.Now()
	err := quiesceHoldProcesses(t.Context())
	if err == nil || len(publicerr.Classify(err).Reason()) > 40 || timer.Since(started) > 4*time.Second {
		t.Fatal("unsafe process view did not fail within bound", err)
	}
}

func TestHoldRefusesUnkillableOrHiddenProcesses(t *testing.T) {
	for _, role := range []string{"survivor", "hidden"} {
		t.Run(role, func(t *testing.T) {
			if role == "survivor" && os.Geteuid() != 0 {
				t.Skip("multiple mapped identities require a privileged namespace test")
			}
			cmd := namespaceCommand(t, role)
			cmd.Args[1] = "-test.run=^TestHoldSourceProcess$"
			if role == "survivor" {
				cmd.SysProcAttr.UidMappings[0].Size = 3
				cmd.SysProcAttr.GidMappings[0].Size = 3
			}
			if output, err := cmd.CombinedOutput(); err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					namespaceUnavailable(t, err)
				}
				t.Fatal(string(output), err)
			}
		})
	}
}

func TestHoldKillsDetachedSourceWriters(t *testing.T) {
	cmd := namespaceCommand(t, "quiesce")
	cmd.Args[1] = "-test.run=^TestHoldSourceProcess$"
	if output, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			namespaceUnavailable(t, err)
		}
		t.Fatal(string(output), err)
	}
}
