package argojob

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldProcessDisappearanceAllowsSafeResume(t *testing.T) {
	o, path, _ := testHoldOwner(t)
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "exit 0"}})
	if frame := finalHold(t, next); frame.Type != "exit" || frame.Code != 0 {
		t.Fatal("exec did not finish", frame)
	}
	child := exec.Command("sh", "-c", "printf 'ready\\n'; read value")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = child.Process.Kill() })
	if _, err = bufio.NewReader(output).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	// Sample a live kernel state, then force disappearance at the exact
	// state-read/signal boundary. Reaping ensures SIGKILL returns ESRCH.
	body, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(child.Process.Pid)).Output()
	if err != nil || len(strings.TrimSpace(string(body))) == 0 {
		t.Fatal("cannot sample live child", string(body), err)
	}
	state := strings.TrimSpace(string(body))[:1]
	_ = input.Close()
	_ = child.Wait()
	scans := 0
	o.mu.Lock()
	o.runtime.quiesce = func(ctx context.Context) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		deadline := holdDeadlineBeforeRetry{Context: ctx, cancel: cancel}
		return sweepHoldProcesses(deadline, func(context.Context) (string, error) { //nolint:contextcheck // Exercise budget expiry exactly at the retry wait.
			scans++
			// This is the last candidate in a complete sweep. All other candidates
			// are gone/protected; ESRCH must leave this completed pass empty.
			return signalHoldProcess(child.Process.Pid, state)
		})
	}
	o.unlock()
	_, next = sendHold(t, path, fixRequest(1, "resume"))
	if frame := finalHold(t, next); frame.Type != "rerunning" {
		t.Fatal("disappeared process blocked safe resume", frame)
	}
	if scans != 1 {
		t.Fatal("disappeared process required another sweep", scans)
	}
}

// End the budget at the retry wait, after the last candidate was signaled.
// A complete empty pass returns before waiting and therefore remains safe.
type holdDeadlineBeforeRetry struct {
	context.Context
	cancel context.CancelFunc
}

func (c holdDeadlineBeforeRetry) Done() <-chan struct{} {
	c.cancel()
	return c.Context.Done()
}

type goneHoldStatReader struct{ err error }

func (r goneHoldStatReader) Read([]byte) (int, error) { return 0, r.err }

func TestHoldProcessDisappearingStatAllowsSafeResume(t *testing.T) {
	for _, gone := range []error{syscall.ESRCH, syscall.ENOENT} {
		t.Run(gone.Error(), func(t *testing.T) {
			o, path, _ := testHoldOwner(t)
			o.mu.Lock()
			o.runtime.quiesce = func(ctx context.Context) error {
				return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
					_, _, err := readHoldProcessRecord(goneHoldStatReader{gone}, 42)
					if holdProcessGone(err) {
						return "", nil
					}
					return "", err
				})
			}
			o.unlock()
			_, next := sendHold(t, path, fixRequest(1, "resume"))
			if frame := finalHold(t, next); frame.Type != "rerunning" {
				t.Fatal("disappearing stat blocked safe resume", frame)
			}
		})
	}
}

func TestHoldProcessDeadlineRejectsStaleEvidence(t *testing.T) {
	for _, detail := range []string{"", "pid=42 state=S signal=sent", "pid=42 state=S signal=operation not permitted"} {
		t.Run(detail, func(t *testing.T) {
			o, path, _ := testHoldOwner(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			scans := 0
			o.mu.Lock()
			o.runtime.quiesce = func(context.Context) error {
				return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
					scans++
					cancel() // Budget ends after sampling, before a new safe empty pass.
					return detail, nil
				})
			}
			o.unlock()
			_, next := sendHold(t, path, fixRequest(1, "resume"))
			frame := finalHold(t, next)
			err := publicerr.Classify(holdProcessReply(frame))
			if frame.Type != "refused" || err.Reason() != "hold scan unavailable; retry resume" || len(o.dispatch) != 0 || scans != 1 {
				t.Fatal("stale or incomplete sweep permitted dispatch or claimed survivors", frame, scans)
			}
			if detail != "" && (!strings.Contains(frame.Detail, "Last observation") || !strings.Contains(frame.Detail, detail)) {
				t.Fatal("stale evidence was not labeled", frame)
			}
			assertProcessRefusalKeepsHold(t, o, path)
		})
	}
}

func TestHoldProcessStatErrorsStayUnsafe(t *testing.T) {
	// Malformed or incomplete records cannot become safe absence, and their
	// private contents must stay out of the scan diagnostic.
	_, _, err := readHoldProcessRecord(strings.NewReader("42 (private argv-env-output marker) invalid"), 42)
	if err == nil || holdProcessGone(err) {
		t.Fatal("malformed process record became absence", err)
	}
	if strings.Contains(fmt.Sprint(err), "private") {
		t.Fatal("process record leaked private bytes", err)
	}
	_, _, err = readHoldProcessRecord(goneHoldStatReader{io.ErrUnexpectedEOF}, 42)
	if err == nil || holdProcessGone(err) {
		t.Fatal("incomplete process record became absence", err)
	}
}
