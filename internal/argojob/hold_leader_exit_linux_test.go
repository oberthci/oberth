package argojob

import (
	"bufio"
	"errors"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHoldKillsLeaderExitSourceWriters(t *testing.T) {
	dir := t.TempDir()
	writer := filepath.Join(dir, "leader-exit")
	source, err := os.ReadFile("testdata/leaderexit.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(dir, "writer.go")
	if err := os.WriteFile(sourcePath, source, 0600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", writer, sourcePath)
	build.Env = controllertest.Environment("CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(output), err)
	}
	t.Setenv("OBERTH_HOLD_TEST_WRITER", writer)
	cmd := namespaceCommand(t, "leader-exit")
	cmd.Args[1] = "-test.run=^TestHoldSourceProcess$"
	if output, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			testwait.NamespaceUnavailable(t, err)
		}
		t.Fatal(string(output), err)
	}
}

func leaderExitSourceWriter(t *testing.T, path string) (*exec.Cmd, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = read.Close(); _ = write.Close() })
	writer := exec.CommandContext(t.Context(), os.Getenv("OBERTH_HOLD_TEST_WRITER"), path)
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
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatal("writer not ready", line, err)
	}
	proc, err := holdProcessTable()
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		record, err := holdProcessStat(proc, writer.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		if record.state == "Z" {
			return writer, write
		}
		select {
		case <-deadline.C:
			t.Fatal("writer leader did not exit", record.state)
		case <-tick.C:
		}
	}
}
