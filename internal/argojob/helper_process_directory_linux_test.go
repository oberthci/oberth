package argojob

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldTaskDirectoryReapedBeforeRead(t *testing.T) {
	child := exec.Command("sh", "-c", "read value")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = child.Process.Kill(); _ = child.Wait() })
	tasks, err := os.Open(fmt.Sprintf("/proc/%d/task", child.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer tasks.Close()
	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait() // Force disappearance between opening and enumerating tasks.
	if _, err = tasks.Readdirnames(128); !holdProcessGone(err) {
		t.Fatal("fixture did not reproduce a vanished procfs directory", err)
	}
	names, err := holdTaskNames(tasks.Readdirnames)
	if len(names) != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("reaped process prevented first resume", names, err)
	}
}

func TestHoldProcessTableFailureCause(t *testing.T) {
	for _, tc := range []struct{ name, path, detail string }{
		{"missing", t.TempDir() + "/missing", "Open container procfs:"},
		{"foreign filesystem", t.TempDir(), "container /proc is not procfs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proc, err := openHoldProcessTable(tc.path)
			if proc != nil {
				_ = proc.Close()
				t.Fatal("untrusted process table accepted")
			}
			failure := publicerr.Classify(err)
			if failure.Reason() != "hold scan unavailable; retry resume" || !strings.Contains(failure.Detail, tc.detail) {
				t.Fatal("scan failure hid its cause", failure)
			}
		})
	}
}

func TestHoldProcessRecordPermissionCause(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user for directory permission failure")
	}
	root := t.TempDir()
	blocked := root + "/42"
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	proc, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	_, _, err = holdProcessRecord(proc, "42/stat", 42)
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(fmt.Sprint(err), root+"/42/stat") || !strings.Contains(fmt.Sprint(err), fmt.Sprintf("euid=%d", os.Geteuid())) {
		t.Fatal("scan permission failure hid operation, procfs path or helper user", err)
	}
}
