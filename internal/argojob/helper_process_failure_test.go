package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestFinishedExecBackgroundThenResume(t *testing.T) {
	_, path, _ := testHoldOwner(t)
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", `sleep 60 </dev/null >/dev/null 2>&1 & printf '%s\n' "$!"`}})
	var output string
	for {
		frame := next()
		if frame.Type == "out" || frame.Type == "err" {
			output += string(frame.Data)
			continue
		}
		if frame.Type != "exit" || frame.Code != 0 {
			t.Fatal("exec did not exit zero", frame)
		}
		break
	}
	pid, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil || pid <= 0 {
		t.Fatal("background process identity missing", output, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	_, next = sendHold(t, path, fixRequest(1, "resume"))
	if frame := finalHold(t, next); frame.Type != "rerunning" {
		t.Fatal("finished exec blocked resume", frame)
	}
	waitHoldProcessExit(t, pid)
}

func waitHoldProcessExit(t *testing.T, pid int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		output, err := exec.CommandContext(ctx, "ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 || err == nil && strings.HasPrefix(strings.TrimSpace(string(output)), "Z") {
			return
		}
		if ctx.Err() != nil {
			t.Fatal("exec background process survived resume", pid, string(output))
		}
		if err != nil {
			t.Fatal("cannot inspect background process", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("exec background process survived resume", pid, string(output))
		case <-tick.C:
		}
	}
}

func TestFinishedExecResumeKeepsCleanupDiagnosis(t *testing.T) {
	for _, reason := range []string{"hold processes remain", "hold scan unavailable; retry resume"} {
		t.Run(reason, func(t *testing.T) {
			checkFinishedExecResumeDiagnosis(t, reason)
		})
	}
}

func TestFrozenHoldScanFailureStatus(t *testing.T) {
	clock := newHoldTestClock()
	r := holdRuntime{now: clock.Now, env: func(string) string { return "" }, quiesce: func(ctx context.Context) error {
		return sweepHoldProcesses(ctx, func(context.Context) (string, error) { return "", syscall.EACCES })
	}}
	o := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 20 * time.Minute, notice: 20 * time.Minute}, 7)
	defer o.close()
	o.mu.Lock()
	o.stopLocked()
	o.captured = true
	o.unlock()
	request := fixRequest(1, "resume")
	_, refused, _, _ := o.admit(t.Context(), request)
	if refused.Remedy != model.HoldAbandonRemedy || refused.Type != "refused" || refused.Reason != "hold scan unavailable; retry resume" || !strings.Contains(refused.Detail, "permission denied") || len(o.dispatch) != 0 {
		t.Fatal("scan permission failure lost its cause or dispatched", refused)
	}
	_, status, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	assertFrozenScanStatus(t, status, refused)

	// The exact dispatch receipt must remain available after a lost reply.
	request.Op = "status"
	_, receipt, _, _ := o.admit(t.Context(), request)
	assertFrozenScanReceipt(t, receipt, refused)
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "abandon", Op: "release"})
	if frame.Type != "closed" {
		t.Fatal("frozen hold could not be abandoned", frame)
	}
}

func assertFrozenScanReceipt(t *testing.T, receipt, refused holdFrame) {
	t.Helper()
	if receipt.Remedy != model.HoldAbandonRemedy || receipt.Type != refused.Type || receipt.OperationID != refused.OperationID || receipt.Refusal != refused.Refusal || receipt.Detail != refused.Detail {
		t.Fatal("scan receipt changed", receipt, refused)
	}
	for _, frame := range []holdFrame{refused, receipt} {
		err := publicerr.Classify(holdProcessReply(frame))
		if err.Remedy() != model.HoldAbandonRemedy || err.Detail != refused.Detail {
			t.Fatal("public decoder lost frozen recovery advice", err)
		}
	}
}

func TestUnfrozenHoldScanFailureRetry(t *testing.T) {
	clock := newHoldTestClock()
	r := holdRuntime{now: clock.Now, env: func(string) string { return "" }, quiesce: func(context.Context) error {
		return holdProcessFailure("hold scan unavailable; retry resume", "permission denied")
	}}
	o := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 20 * time.Minute, notice: 20 * time.Minute}, 7)
	defer o.close()
	request := fixRequest(1, "resume")
	_, refused, _, _ := o.admit(t.Context(), request)
	failure := publicerr.Classify(holdProcessReply(refused))
	if refused.Type != "refused" || !strings.HasPrefix(failure.Remedy(), "Retry resume;") || o.closing {
		t.Fatal("transient scan failure lost retry advice", refused, failure)
	}
	request.Op = "status"
	_, receipt, _, _ := o.admit(t.Context(), request)
	if receipt.Remedy != refused.Remedy {
		t.Fatal("transient receipt changed recovery advice", receipt, refused)
	}
	o.mu.Lock()
	o.runtime.quiesce = nil
	o.unlock()
	_, retry, _, _ := o.admit(t.Context(), fixRequest(1, "retry"))
	if retry.Type != "rerunning" || len(o.dispatch) != 1 {
		t.Fatal("transient failure prevented explicit retry", retry)
	}
}

func assertFrozenScanStatus(t *testing.T, status, refused holdFrame) {
	t.Helper()
	if status.Type != "held" || status.Refusal != refused.Refusal || status.Reason != refused.Reason || status.Detail != refused.Detail || status.Remedy != model.HoldAbandonRemedy || status.Generation != 1 || status.RemainingMS <= 0 {
		t.Fatal("frozen hold status hid the failed scan", status, refused)
	}
}

func checkFinishedExecResumeDiagnosis(t *testing.T, reason string) {
	t.Helper()
	o, path, _ := testHoldOwner(t)
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "exit 0"}})
	if f := finalHold(t, next); f.Type != "exit" || f.Code != 0 {
		t.Fatal("inspection did not finish", f)
	}
	failure := publicerr.New(publicerr.InvalidTransition, reason, "Resume stops held processes; retry after they exit, or abandon the hold if they cannot be stopped.", nil)
	if reason == "hold scan unavailable; retry resume" {
		failure = publicerr.New(publicerr.InvalidTransition, reason, "Retry resume; if process inspection stays unavailable, abandon the hold and check the container's procfs.", nil)
	}
	failure.Detail = "pid=42 state=S signal=permission denied"
	o.mu.Lock()
	o.runtime.quiesce = func(context.Context) error { return failure }
	o.unlock()
	request := fixRequest(1, "resume")
	_, next = sendHold(t, path, request)
	frame := finalHold(t, next)
	// Use the actual framed socket reply and server-side conversion.
	h := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1}}
	err := publicerr.Classify(holdInputRefusal(frame, h, request.OperationID))
	if frame.Type != "refused" || err == nil || err.Error() != failure.Error() {
		t.Fatal("cleanup diagnosis lost after finished exec", frame, err)
	}
	if len(frame.Reason) > 40 || len(o.dispatch) != 0 {
		t.Fatal("invalid refusal or unsafe dispatch", frame)
	}
	assertProcessRefusalKeepsHold(t, o, path)
	// A transient cleanup failure does not poison an explicit retry.
	o.mu.Lock()
	o.runtime.quiesce = nil
	o.unlock()
	_, next = sendHold(t, path, fixRequest(1, "retry"))
	if frame = finalHold(t, next); frame.Type != "rerunning" {
		t.Fatal("finished exec blocked resume", frame)
	}
}

func assertProcessRefusalKeepsHold(t *testing.T, o *holdOwner, path string) {
	t.Helper()
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	frame := finalHold(t, next)
	if frame.Type != "held" || frame.RemainingMS != o.timeLeft().Milliseconds() || frame.RemainingMS <= 0 {
		t.Fatal("cleanup refusal consumed the hold", frame)
	}
}

func TestCaptureKeepsCleanupDiagnosis(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		t.Run(strconv.FormatBool(recovery), func(t *testing.T) {
			checkCaptureCleanupDiagnosis(t, recovery)
		})
	}
}

type lostProcessCaptureReply struct{ Pods }

func (p lostProcessCaptureReply) Exec(ctx context.Context, q ExecRequest) error {
	if q.Command[1] == "capture" {
		q.Out, q.Err = io.Discard, io.Discard
		_ = p.Pods.Exec(ctx, q)
		return errors.New("capture reply lost")
	}
	return p.Pods.Exec(ctx, q)
}

func checkCaptureCleanupDiagnosis(t *testing.T, recovery bool) {
	t.Helper()
	f := newPatchFixture(t)
	h, _ := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	failure := publicerr.New(publicerr.InvalidTransition, "hold processes remain", "Resume stops held processes; retry after they exit, or abandon the hold if they cannot be stopped.", nil)
	failure.Detail = "pid=42 state=D signal=sent"
	o.runtime.quiesce = func(context.Context) error { return failure }
	if recovery {
		f.e.config.Pods = lostProcessCaptureReply{Pods: f.pods}
	}
	err := publicerr.Classify(f.fold(t, h))
	if err.Reason() != failure.Reason() || err.Detail != failure.Detail || err.Remedy() != failure.Remedy() {
		t.Fatal("capture lost process identity or remedy", err)
	}
	if o.closed || o.closing || o.timeLeft() <= 0 {
		t.Fatal("capture failure ended the hold")
	}
}

func TestEarlyHoldEndLogsReason(t *testing.T) {
	for _, cause := range []string{"context canceled", "signal: terminated", "hold released"} {
		t.Run(cause, func(t *testing.T) {
			r, clock := testHoldRuntime(t)
			signals := make(chan os.Signal, 1)
			r.signals = signals
			r.server = &holdServer{}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			w := &holdReadyWriter{ready: make(chan struct{})}
			config, err := r.configuration()
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan int, 1)
			go func() { ended <- r.hold(ctx, config, 7, w) }()
			<-clock.timers
			<-w.ready
			switch cause {
			case "context canceled":
				cancel()
			case "signal: terminated":
				signals <- syscall.SIGTERM
			case "hold released":
				r.server.owner.Load().close()
			}
			if code := <-ended; code != 7 {
				t.Fatal("early close changed authored result", code)
			}
			if !awaitHoldDiagnostic(t, w, cause) {
				t.Fatal("early hold end has no reason", cause, holdDiagnosticText(w))
			}
		})
	}
}

func TestProcessCleanupTimeoutNeedsLivenessEvidence(t *testing.T) {
	for _, detail := range []string{"", "pid=42 state=D signal=sent"} {
		err := publicerr.Classify(holdProcessFailure("hold processes remain", detail))
		if err.Detail == "" || len(err.Reason()) > 40 || !strings.Contains(err.Remedy(), "hold") {
			t.Fatal("cleanup deadline lost diagnosis", err)
		}
		if detail == "" && err.Reason() != "hold scan unavailable; retry resume" {
			t.Fatal("incomplete scan asserted surviving processes", err)
		}
		if detail != "" && !strings.Contains(err.Detail, detail) {
			t.Fatal("cleanup deadline lost process identity", err)
		}
	}
}

func TestEarlyHoldEndReceiptSurvivesBlockedLog(t *testing.T) {
	r, clock := testHoldRuntime(t)
	signals := make(chan os.Signal, 1)
	r.signals, r.server = signals, &holdServer{}
	w := &blockedHoldDiagnostic{match: "hold ended", started: make(chan struct{}), release: make(chan struct{}), initial: make(chan struct{}, 1)}
	defer close(w.release)
	config, err := r.configuration()
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan int, 1)
	go func() { ended <- r.hold(t.Context(), config, 7, w) }()
	<-clock.timers
	<-w.initial
	signals <- syscall.SIGTERM
	if code := <-ended; code != 7 {
		t.Fatal("early close changed authored result", code)
	}
	body, err := os.ReadFile(filepath.Join(r.root, "result.json"))
	var receipt struct {
		Reason string `json:"reason"`
	}
	if err != nil || json.Unmarshal(body, &receipt) != nil || receipt.Reason != "signal: terminated" {
		t.Fatal("early hold end lost its terminal reason", string(body), err)
	}
}
