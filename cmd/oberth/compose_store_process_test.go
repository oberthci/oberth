//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/testwait"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"
)

func startConditionStore(t *testing.T) string {
	t.Helper()
	started := time.Now() //nolint:forbidigo // Startup diagnostics measure the test's wall-clock wait.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	ctx, cancel := testwait.Context(t)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, "bao", "server", "-dev", "-dev-no-store-token", "-dev-listen-address="+address, "-dev-root-token-id=condition-fixture-root")
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(), "HOME="+command.Dir)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	var output conditionStoreOutput
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatalf("local store did not start after %s: %v\n%s", time.Since(started), err, output.String()) //nolint:forbidigo // Elapsed wall time diagnoses loaded hosts.
	}
	requests, stopRequests := context.WithCancel(ctx)
	defer stopRequests()
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = command.Wait()
		stopRequests()
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	if err := waitConditionStore(requests, done, address); err != nil {
		cancel()
		<-done
		t.Fatalf("local store startup failed after %s: %v; %s (%v)\n%s", time.Since(started), err, command.ProcessState, waitErr, output.String()) //nolint:forbidigo // Elapsed wall time diagnoses loaded hosts.
	}
	return address
}

func waitConditionStore(ctx context.Context, done <-chan struct{}, address string) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return errors.New("process exited before readiness")
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+address+"/v1/sys/health", nil)
			response, err := http.DefaultClient.Do(req)
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
	}
}

const conditionStoreOutputLimit = 64 << 10

// Cmd serializes this shared writer; String is read after the waiter joins.
// Only complete, credential-free lines enter the retained diagnostic tail.
type conditionStoreOutput struct {
	data, line  []byte
	discardLine bool
}

func (b *conditionStoreOutput) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		fragment, rest, complete := bytes.Cut(p, []byte{'\n'})
		if len(b.line)+len(fragment) > conditionStoreOutputLimit {
			b.line = b.line[:0]
			b.discardLine = true
		}
		if !b.discardLine {
			b.line = append(b.line, fragment...)
		}
		if complete {
			b.finishLine()
		}
		p = rest
	}
	return n, nil
}

func (b *conditionStoreOutput) finishLine() {
	if !b.discardLine && !conditionStoreCredentialLine(b.line) {
		b.keep(b.line)
		b.keep([]byte{'\n'})
	}
	b.line = b.line[:0]
	b.discardLine = false
}

func conditionStoreCredentialLine(line []byte) bool {
	text := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '\'' || r == '"' {
			return -1
		}
		return unicode.ToLower(r)
	}, string(line))
	for _, label := range []string{"roottoken", "unsealkey", "token=", "token:", "key=", "key:"} {
		if strings.Contains(text, label) {
			return true
		}
	}
	return false
}

func (b *conditionStoreOutput) keep(p []byte) {
	if len(p) >= conditionStoreOutputLimit {
		b.data = append(b.data[:0], p[len(p)-conditionStoreOutputLimit:]...)
		return
	}
	if excess := len(b.data) + len(p) - conditionStoreOutputLimit; excess > 0 {
		b.data = b.data[:copy(b.data, b.data[excess:])]
	}
	b.data = append(b.data, p...)
}

func (b *conditionStoreOutput) String() string {
	if len(b.line) > 0 || b.discardLine {
		b.finishLine()
	}
	lines := strings.Split(strings.TrimSuffix(string(b.data), "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return strings.Join(lines, "\n")
}
