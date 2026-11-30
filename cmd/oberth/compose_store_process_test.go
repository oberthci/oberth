//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func startConditionStore(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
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
		t.Fatalf("local store did not start: %v\n%s", err, output.String())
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
		t.Fatalf("local store startup failed: %v; %s (%v)\n%s", err, command.ProcessState, waitErr, output.String())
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

type conditionStoreOutput struct {
	mu   sync.Mutex
	data []byte
}

func (b *conditionStoreOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if len(p) >= conditionStoreOutputLimit {
		b.data = append(b.data[:0], p[len(p)-conditionStoreOutputLimit:]...)
	} else {
		if excess := len(b.data) + len(p) - conditionStoreOutputLimit; excess > 0 {
			b.data = b.data[:copy(b.data, b.data[excess:])]
		}
		b.data = append(b.data, p...)
	}
	return n, nil
}

func (b *conditionStoreOutput) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := strings.Split(strings.TrimSuffix(string(b.data), "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return strings.Join(lines, "\n")
}
