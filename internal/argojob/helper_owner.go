package argojob

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

type holdOwner struct {
	mu              sync.Mutex
	scanStatus      atomic.Pointer[holdOwner]
	commandDuration time.Duration
	snapshot        assistpatch.Snapshot
	gitIndex        *assistpatch.GitIndex
	manifest        assistpatch.Manifest
	delivered       map[string]assistpatch.Stamp
	candidate       assistpatch.Capture
	captureErr      error
	manifestErr     error
	manifestDigest  string
	inputs          []holdInputSnapshot
	inputErr        error
	captured        bool
	captureReply    *holdCaptureReply
	rerunRefusal    *holdFrame
	pendingRerun    *holdRequest
	closing, closed bool
	rerun           *holdRequest
	generation      int64
	results         map[int64]model.HoldResult
	dispatch        chan holdRequest
	completed       chan holdCommandResult
	active          *exec.Cmd
	activeDone      chan struct{}
	originalExit    int
	outcome         string
	children        map[int]*inspection
	runtime         holdRuntime
	config          holdConfig
	since, deadline time.Time
	pausedAt        time.Time
	deadlineChanged chan struct{}
	stopped, done   chan struct{}
}

type holdCommandResult struct {
	request  holdRequest
	code     int
	duration time.Duration
}

func newHoldOwner(ctx context.Context, r holdRuntime, c holdConfig, code int) *holdOwner {
	since := r.now()
	o := &holdOwner{deadlineChanged: make(chan struct{}, 1), runtime: r, config: c, commandDuration: r.commandDuration, originalExit: code, generation: 1, since: since, deadline: since.Add(c.ttl), children: map[int]*inspection{}, stopped: make(chan struct{}), done: make(chan struct{}), dispatch: make(chan holdRequest, 1), completed: make(chan holdCommandResult, 1), results: map[int64]model.HoldResult{}}
	o.captureEntry(ctx)
	o.publishStatusLocked(false)
	return o
}

func (r holdRuntime) hold(ctx context.Context, c holdConfig, code int, diagnostic io.Writer) int {
	r.streams.Err = diagnostic
	path := filepath.Join(r.root, "hold.sock")
	// Darwin bind follows dangling symlinks; an occupied path cannot own a hold.
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		if err == nil {
			err = fmt.Errorf("hold socket path already exists")
		}
		return holdDiagnostic(diagnostic, code, err)
	}
	o := newHoldOwner(ctx, r, c, code)
	timer := r.after(o.timeLeft())
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return holdDiagnostic(diagnostic, code, err)
	}
	defer listener.Close()
	defer o.close()
	defer o.saveResult()
	if err = os.Chmod(listener.Addr().String(), 0600); err != nil {
		return holdDiagnostic(diagnostic, code, err)
	}
	go o.serve(ctx, listener)
	diagnostics := newHoldDiagnostics(diagnostic)
	defer close(diagnostics)
	holdFailureDiagnostic(code, o.effectiveDeadline(ctx), diagnostics)
	return o.loop(ctx, timer, diagnostics)
}

func (o *holdOwner) loop(ctx context.Context, timer <-chan time.Time, diagnostics io.Writer) int {
	for {
		select {
		case request := <-o.dispatch:
			o.startAuthored(request)
		case result := <-o.completed:
			if o.finishAuthored(ctx, result) {
				return o.authoredExit()
			}
			timer = o.resumeExpiryTimer(timer)
			_, _ = fmt.Fprintf(diagnostics, "oberth-hold: fix command failed\n%s", holdFailureMessage(result.code, o.effectiveDeadline(ctx)))
		case <-o.deadlineChanged:
			timer = o.expiryTimer()
		case <-timer:
			if !o.expire() {
				timer = o.expiryTimer()
				continue
			}
			_, _ = fmt.Fprintln(diagnostics, "oberth-hold: hold expired")
			o.outcome = "expired"
			return o.end(syscall.SIGTERM)
		case <-ctx.Done():
			return o.end(syscall.SIGTERM)
		case s := <-o.runtime.signals:
			if !routineHoldSignal(s) {
				return o.end(s)
			}
		case <-o.done:
			return o.end(syscall.SIGTERM)
		}
	}
}

func holdFailureDiagnostic(code int, deadline time.Time, w io.Writer) {
	_, _ = io.WriteString(w, holdFailureMessage(code, deadline))
}
func holdFailureMessage(code int, deadline time.Time) string {
	return fmt.Sprintf("oberth-hold: command exited %d; held for a fix until %s UTC; an agent can release the hold\n", code, deadline.UTC().Format("15:04"))
}
func (o *holdOwner) close() { o.mu.Lock(); defer o.unlock(); o.closeLocked() }
func (o *holdOwner) closeLocked() {
	o.closed = true
	o.stopLocked()
	select {
	case <-o.done:
	default:
		close(o.done)
	}
}
func (o *holdOwner) stopLocked() {
	if !o.closing {
		o.closing = true
		close(o.stopped)
	}
	for pid := range o.children {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}
func (o *holdOwner) serve(ctx context.Context, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go o.request(ctx, conn)
	}
}
func (o *holdOwner) request(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	// Request framing stays bounded even when a rerun outlives idle expiry.
	_ = conn.SetReadDeadline(o.runtime.now().Add(time.Second))
	stream := &holdStream{conn: conn, now: o.runtime.now}
	var r holdRequest
	if err := readHoldFrame(conn, &r); err != nil {
		_ = stream.send(holdFrame{Type: "refused", Reason: "invalid request"})
		return
	}
	// Execution uses its own budget; keep watching for a later disconnect.
	_ = conn.SetReadDeadline(time.Time{})
	if privilegedHoldOp(r.Op) && (o.runtime.rerunPeer == nil || !o.runtime.rerunPeer(conn)) {
		_ = stream.send(holdFrame{Type: "refused", Generation: r.Generation, OperationID: r.OperationID, Reason: "rerun requires server exec"})
		return
	}
	if patchHoldOperation(r.Op) {
		o.patchRequest(ctx, r, stream)
		return
	}
	cmd, frame, budget, release := o.admit(ctx, r)
	if cmd == nil {
		if release {
			o.awaitAuthored()
		}
		_ = stream.send(frame)
		if release {
			o.close()
		}
		return
	}
	stream.generation, stream.operationID = r.Generation, r.OperationID
	o.execute(conn, stream, cmd, budget)
}

func patchHoldOperation(op string) bool {
	switch op {
	case "capture", "capture-result", "unseal", "rehydrate", "preview":
		return true
	}
	return false
}

func validHoldRequest(r holdRequest) bool {
	if r.Version != holdProtocol || r.UID == "" || r.TimeoutMS < 0 || r.TimeoutMS > MaxExecTimeout.Milliseconds() || len(r.Argv) > 256 || len(r.OperationID) > 128 || r.Generation < 0 {
		return false
	}
	return validHoldOperation(r)
}
func validHoldOperation(r holdRequest) bool {
	switch r.Op {
	case "status":
		return r.Generation == 0 || r.OperationID != ""
	case "release":
		return r.Generation > 0
	case "exec":
		return r.Generation > 0 && r.OperationID != "" && len(r.Argv) > 0 && r.Argv[0] != ""
	case "pause", "unpause", "rerun", "capture", "capture-result", "unseal", "rehydrate", "preview":
		return r.Generation > 0 && r.OperationID != ""
	}
	return false
}

// Command start, inspection shutdown and input validation share the close mutex.
func (o *holdOwner) admit(ctx context.Context, r holdRequest) (*inspection, holdFrame, <-chan time.Time, bool) {
	if r.Op == "status" {
		if snapshot := o.scanStatus.Load(); snapshot != nil {
			return nil, snapshot.replyLocked(r), nil, false
		}
	}
	o.mu.Lock()
	defer o.unlock()
	frame := o.replyLocked(r)
	if frame.Type != "" {
		return nil, frame, nil, r.Op == "release" && frame.Type == "closed" && frame.OperationID == r.OperationID
	}
	if r.Op == "rerun" {
		if o.sourceUnsealed() {
			return nil, holdFrame{Type: "refused", Generation: r.Generation, OperationID: r.OperationID, Refusal: "hold_source_unsealed", Reason: "source capture required"}, nil, false
		}
		o.rerunRefusal = nil
		o.pendingRerun = &r
		defer func() { o.pendingRerun = nil }()
		o.publishStatusLocked(true)
		wasClosing := o.closing
		o.stopLocked()
		if refusal := o.checkRerun(ctx); refusal != nil {
			if !wasClosing {
				o.closing = false
				o.stopped = make(chan struct{})
			}
			refusal.Generation, refusal.OperationID = r.Generation, r.OperationID
			o.rerunRefusal = refusal
			return nil, *refusal, nil, false
		}
		o.rerunRefusal = nil
		o.waitLocked(false)
		o.acceptCapture()
		o.rerun = &r
		o.dispatch <- r
		return nil, holdFrame{Type: "rerunning", Generation: r.Generation, OperationID: r.OperationID}, nil, false
	}
	child, err := o.runtime.start(r.Argv)
	if err != nil {
		return nil, holdFrame{Type: "start_failed", Generation: o.generation, OperationID: r.OperationID, Reason: "command could not start"}, nil, false
	}
	child.stopped = o.stopped
	o.children[child.cmd.Process.Pid] = child
	remaining := o.remainingLocked()
	timeout := time.Duration(r.TimeoutMS) * time.Millisecond
	if timeout == 0 {
		timeout = DefaultExecTimeout
	}
	return child, holdFrame{}, o.runtime.after(min(timeout, remaining)), false
}

func privilegedHoldOp(op string) bool {
	switch op {
	case "pause", "unpause", "rerun", "capture", "capture-result", "unseal", "rehydrate", "preview":
		return true
	}
	return false
}
