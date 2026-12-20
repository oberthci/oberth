package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"golang.org/x/sys/unix"
)

func TestBinaryStderrContainsOnlyProductDiagnostics(t *testing.T) {
	t.Parallel()
	binary := composeBinary(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "tool", "run_get", "-")
	var out, diagnostic bytes.Buffer
	input, stdin := binaryInputPair(t)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &out, &diagnostic
	defer func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()
	// The write exceeds the socket's send buffer but leaves room in the tool's
	// input limit. It completes only after the actual binary begins reading.
	if _, err := io.WriteString(input, strings.Repeat(" ", apicontract.RequestBytes/2)); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(input, "{"); err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	_ = cmd.Wait()
	if strings.Contains(diagnostic.String(), "Hydrator config") || strings.Contains(diagnostic.String(), `"level"`) || out.Len() != 0 {
		t.Fatalf("dependency wrote command diagnostics: %s / %s", out.String(), diagnostic.String())
	}
	if !strings.Contains(diagnostic.String(), "Command arguments are invalid.") {
		t.Fatal("product refusal missing", diagnostic.String())
	}
}

func binaryInputPair(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	syscall.ForkLock.RLock()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	input := os.NewFile(uintptr(pair[0]), "test tool input")
	stdin := os.NewFile(uintptr(pair[1]), "test tool stdin")
	t.Cleanup(func() { _ = input.Close(); _ = stdin.Close() })
	if err := unix.SetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_SNDBUF, 4096); err != nil {
		t.Fatal(err)
	}
	if size, err := unix.GetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_SNDBUF); err != nil || size >= apicontract.RequestBytes/2 {
		t.Fatal("test stdin send buffer exceeds readiness write", size, err)
	}
	return input, stdin
}
