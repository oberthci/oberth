package argojob

import (
	"bufio"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
		checkRealProcessSummaries(t)
	}
	timer := clock.RealClock{}
	started := timer.Now()
	err := quiesceHoldProcesses(t.Context())
	if err == nil || len(publicerr.Classify(err).Reason()) > 40 || timer.Since(started) > 4*time.Second {
		t.Fatal("unsafe process view did not fail within bound", err)
	}
}

const (
	summaryArgMarker = "private-summary-argv"
	summaryEnvMarker = "private-summary-environment"
	summaryOutMarker = "private-summary-output"
)

func summaryChildren(t *testing.T, uid uint32) []*exec.Cmd {
	t.Helper()
	children := make([]*exec.Cmd, 12)
	for i := range children {
		child := exec.Command("sh", "-c", `printf '%s\n' "$2"; read value`, summaryArgMarker, summaryArgMarker, summaryOutMarker)
		child.Env = controllertest.Environment("OBERTH_SUMMARY_PRIVATE=" + summaryEnvMarker)
		child.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid, NoSetGroups: true}}
		input, err := child.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = input.Close() })
		output, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = child.Start(); err != nil {
			t.Fatal(err)
		}
		if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != summaryOutMarker+"\n" {
			t.Fatal("summary child did not publish its output marker", line, err)
		}
		children[i] = child
	}
	return children
}

func checkRealProcessSummaries(t *testing.T) {
	t.Helper()
	// With twelve live children, at least four must be cleaned after the
	// eight-entry diagnostic fills, regardless of procfs enumeration order.
	children := summaryChildren(t, 2)
	assertRealProcessSummary(t, children, "sent")
	for _, child := range children {
		wait := make(chan error, 1)
		go func() { wait <- child.Wait() }()
		select {
		case err := <-wait:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal("summary child did not receive cleanup signal", err)
			}
		case <-clock.RealClock{}.After(2 * time.Second):
			t.Fatal("process beyond summary cap survived cleanup")
		}
	}
	children = summaryChildren(t, 1)
	// PID 1's exit tears down this private namespace, including denied children.
	if err := syscall.Setuid(2); err != nil {
		t.Fatal(err)
	}
	assertRealProcessSummary(t, children, syscall.EPERM.Error())
}

func assertRealProcessSummary(t *testing.T, children []*exec.Cmd, signal string) {
	t.Helper()
	proc, err := holdProcessTable()
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	summary, err := killHoldProcesses(t.Context(), proc, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{summaryArgMarker, summaryEnvMarker, summaryOutMarker} {
		if strings.Contains(summary, marker) {
			t.Fatal("real process summary exposed private data", summary)
		}
	}
	entries := strings.Split(summary, "; ")
	if len(entries) != 8 {
		t.Fatal("real process summary exceeded or lost its eight-entry bound", summary)
	}
	pids := map[int]bool{}
	for _, child := range children {
		pids[child.Process.Pid] = true
	}
	pattern := regexp.MustCompile(fmt.Sprintf(`^pid=([0-9]+) state=[A-Z] signal=%s$`, regexp.QuoteMeta(signal)))
	for _, entry := range entries {
		match := pattern.FindStringSubmatch(entry)
		if match == nil {
			t.Fatal("real process summary lost bounded PID/state/signal fields", entry)
		}
		pid, err := strconv.Atoi(match[1])
		if err != nil || !pids[pid] {
			t.Fatal("real process summary repeated or invented a PID", entry)
		}
		delete(pids, pid)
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
					testwait.NamespaceUnavailable(t, err)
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
			testwait.NamespaceUnavailable(t, err)
		}
		t.Fatal(string(output), err)
	}
}
