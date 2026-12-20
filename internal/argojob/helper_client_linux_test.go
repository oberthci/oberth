package argojob

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestHoldClientProtectionProcess(t *testing.T) {
	role := os.Getenv("OBERTH_HOLD_CLIENT_ROLE")
	if role == "" {
		return
	}
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if role == "traced" {
		waitForHoldClientTracer(t)
	}
	var diagnostic bytes.Buffer
	code := (holdRuntime{}).client(t.Context(), nil, HoldIO{Out: io.Discard, Err: &diagnostic})
	dumpable, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil || dumpable != 0 {
		t.Fatal("authenticating client remained dumpable", dumpable, err)
	}
	if role == "traced" {
		if code != 125 || !strings.Contains(diagnostic.String(), "hold client is traced") {
			t.Fatal("traced client processed arguments", code, diagnostic.String())
		}
	} else if code != 120 || !strings.Contains(diagnostic.String(), "missing operation") {
		t.Fatal("untraced client refused", code, diagnostic.String())
	}
}

func waitForHoldClientTracer(t *testing.T) {
	t.Helper()
	if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}

func TestHoldClientNotDumpable(t *testing.T) {
	cmd := holdClientProcess(t, "dumpable")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal("client protection failed", err, string(out))
	}
}

func TestHoldClientRefusesTracer(t *testing.T) {
	cmd := holdClientProcess(t, "traced")
	// A seized tracee stops on every signal until its tracer continues it,
	// and this test never continues it. Go's async preemption sends SIGURG,
	// which would stop the child for good on a loaded host.
	cmd.Env = append(cmd.Env, "GODEBUG=asyncpreemptoff=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	out := startHoldClientProcess(t, cmd)
	if line, err := out.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatal("trace fixture did not start", line, err)
	}
	// SEIZE establishes a real TracerPid without stopping the child.
	if err := unix.PtraceSeize(cmd.Process.Pid); err != nil {
		t.Fatal("cannot trace client", err)
	}
	if _, err := io.WriteString(in, "continue\n"); err != nil {
		t.Fatal(err)
	}
	remaining, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal("tracer refusal failed", err, string(remaining), diagnostic.String())
	}
}

func holdClientProcess(t *testing.T, role string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHoldClientProtectionProcess$")
	cmd.Env = controllertest.Environment("OBERTH_HOLD_CLIENT_ROLE="+role, "GORACE=atexit_sleep_ms=0")
	return cmd
}

func startHoldClientProcess(t *testing.T, cmd *exec.Cmd) *bufio.Reader {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return bufio.NewReader(out)
}
