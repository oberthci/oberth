package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func timeoutHoldTemplate(t *testing.T) *wf.Template {
	t.Helper()
	leaf := &wf.Template{Name: "leaf", ActiveDeadlineSeconds: new(intstr.FromInt(60)), Container: &core.Container{Command: []string{"sh"}}}
	if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: leaf}, nativebinding.Preparation{Assist: true, HoldTTL: time.Minute, HoldNoticeTTL: time.Minute, HelperImage: "helper"}, admissioncontract.PlanEntry{HoldEligible: true}); err != nil {
		t.Fatal(err)
	}
	values := armedEnvironment(leaf.Container)
	if leaf.ActiveDeadlineSeconds == nil || leaf.ActiveDeadlineSeconds.String() != "180" || values["OBERTH_HOLD_DEADLINE_SECONDS"].Value != "60" {
		t.Fatal("armed command or native deadline lost", leaf.ActiveDeadlineSeconds)
	}
	return leaf
}

// Exercise the helper command budget with a real child and an injected clock.
// The authenticated receipt carries the extended native Pod lifetime.
func TestTimeoutHoldNativePatchResume(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(map[bool]string{false: "expires", true: "patch passes"}[resume], func(t *testing.T) {
			f := newTimeoutHoldFixture(t, func(context.Context) error { return nil })
			f.timeout(t)
			if resume {
				f.resume(t)
				return
			}
			f.clock.advance(time.Minute)
			f.idle <- f.clock.Now()
			if code := <-f.ended; code != 124 {
				t.Fatal("expiry lost timeout exit", code)
			}
		})
	}
}

type timeoutHoldFixture struct {
	r     holdRuntime
	clock *holdTestClock
	log   *timeoutHoldLog
	write *os.File
	ended chan int
	idle  chan time.Time
}

func newTimeoutHoldFixture(t *testing.T, quiesce func(context.Context) error) *timeoutHoldFixture {
	t.Helper()
	leaf := timeoutHoldTemplate(t)
	r, clock := portableTimeoutRuntime(t)
	start := clock.Now().Add(-time.Second)
	seconds, err := strconv.ParseInt(leaf.ActiveDeadlineSeconds.String(), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	writeTimeoutPodTime(t, r.timingRoot, assistpatch.HoldStartFile, start)
	if err := os.WriteFile(filepath.Join(r.timingRoot, assistpatch.HoldDeadlineFile), []byte(start.Add(time.Duration(seconds)*time.Second).Format(time.RFC3339Nano)), 0444); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "a"), []byte("broken\n"), 0644); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"OBERTH_HOLD_SOURCE": "1", "OBERTH_HOLD_POD_UID": "uid"}
	for _, v := range leaf.Container.Env {
		if v.ValueFrom == nil {
			values[v.Name] = v.Value
		}
	}
	r.env = func(k string) string { return values[k] }
	r.sourceRoot = source
	r.rerunPeer = func(net.Conn) bool { return true }
	r.quiesce = quiesce
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = write.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	f := &timeoutHoldFixture{r: r, clock: clock, log: &timeoutHoldLog{lines: make(chan string, 16)}, write: write, ended: make(chan int, 1)}
	go func() {
		f.ended <- r.run(ctx, []string{"sh", "-c", `printf 'step log\n'; read line; test "$(cat "$1")" = fixed`, "sh", filepath.Join(source, "a")}, HoldIO{In: input, Out: f.log, Err: f.log})
	}()
	return f
}
func (f *timeoutHoldFixture) timeout(t *testing.T) {
	t.Helper()
	first := <-f.clock.timers
	if f.clock.duration(first) != time.Minute {
		t.Fatal("wrong original budget", f.clock.duration(first))
	}
	f.log.await(t, "step log")
	f.clock.advance(time.Minute)
	first <- f.clock.Now()
	f.idle = <-f.clock.timers
	f.log.await(t, "held for a fix")
	if reply := f.request(t, holdRequest{Op: "offer"}); reply.Type != "held" {
		t.Fatal("hold could not be offered", reply)
	}
	f.idle = <-f.clock.timers
	status := f.request(t, holdRequest{Op: "status"})
	raw, _ := json.Marshal(status)
	if status.Type != "held" || !strings.Contains(string(raw), `"reason":"patch-only hold"`) {
		t.Fatal("timeout is not a patch-only hold", string(raw))
	}
	reply := f.request(t, holdRequest{Op: "exec", Argv: []string{"true"}})
	if reply.Type != "refused" || reply.Reason != "patch-only hold: exec disabled" {
		t.Fatal("timed-out exec accepted", reply)
	}
	if f.clock.duration(f.idle) != time.Minute {
		t.Fatal("hold lacks full bounded window", f.clock.duration(f.idle))
	}
}
func (f *timeoutHoldFixture) request(t *testing.T, r holdRequest) holdFrame {
	t.Helper()
	r.Version, r.UID, r.Generation, r.OperationID = holdProtocol, "uid", 1, r.Op
	_, next := sendHold(t, f.r.socket, r)
	return finalHold(t, next)
}
func (f *timeoutHoldFixture) resume(t *testing.T) {
	t.Helper()
	submission, err := assistpatch.ParseSubmission(t.Context(), "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-broken\n+fixed\n")
	if err != nil {
		t.Fatal(err)
	}
	capture, err := submission.Capture(t.Context(), map[string]assistpatch.File{"a": {Data: []byte("broken\n")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reply := f.request(t, holdRequest{Op: "apply", Submission: &capture}); reply.Type != "exit" || reply.Code != 0 {
		t.Fatal("patch refused", reply)
	}
	// Pickup rearms the notice timer before the authored rerun is dispatched.
	f.idle = <-f.clock.timers
	if reply := f.request(t, holdRequest{Op: "capture"}); reply.Type != "exit" {
		t.Fatal("capture refused", reply)
	}
	f.clock.advance(30 * time.Second)
	if reply := f.request(t, holdRequest{Op: "rerun"}); reply.Type != "rerunning" {
		t.Fatal("patched rerun refused", reply)
	}
	fresh := <-f.clock.timers
	if f.clock.duration(fresh) != time.Minute {
		t.Fatal("rerun inherited elapsed deadline", f.clock.duration(fresh))
	}
	f.log.await(t, "step log")
	f.clock.advance(59 * time.Second)
	if _, err := io.WriteString(f.write, "go\n"); err != nil {
		t.Fatal(err)
	}
	if code := <-f.ended; code != 0 {
		t.Fatal("patched rerun did not pass", code)
	}
}

type timeoutHoldLog struct {
	lines chan string
}

func (w *timeoutHoldLog) Write(p []byte) (int, error) {
	w.lines <- string(p)
	return len(p), nil
}
func (w *timeoutHoldLog) await(t *testing.T, want string) {
	t.Helper()
	for {
		select {
		case s := <-w.lines:
			if strings.Contains(s, want) {
				return
			}
		case <-time.After(30 * time.Second):
			t.Fatal("helper I/O did not arrive", want)
		}
	}
}

func TestTimeoutHoldCancellationWins(t *testing.T) {
	for _, signal := range []bool{false, true} {
		t.Run(map[bool]string{false: "context", true: "signal"}[signal], func(t *testing.T) {
			timeoutHoldTemplate(t)
			clock := newHoldTestClock()
			root := holdTempDir(t)
			timing := t.TempDir()
			writeTimeoutPodTime(t, timing, assistpatch.HoldStartFile, clock.Now())
			values := map[string]string{"OBERTH_HOLD_ATTEMPT": "0", "OBERTH_HOLD_LIMIT": "0", "OBERTH_HOLD_TTL": "60", "OBERTH_HOLD_NOTICE_TTL": "60", "OBERTH_HOLD_POD_UID": "uid", "OBERTH_HOLD_PROTOCOL": "3", "OBERTH_HOLD_DEADLINE_SECONDS": "60"}
			signals := make(chan os.Signal, 1)
			r := holdRuntime{root: root, timingRoot: timing, socket: filepath.Join(root, "hold.sock"), listen: listenTestHoldSocket, env: func(k string) string { return values[k] }, now: clock.Now, after: clock.After, signals: signals}
			input, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer write.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ended := make(chan int, 1)
			go func() {
				ended <- r.run(ctx, []string{"sh", "-c", "read line"}, HoldIO{In: input, Out: io.Discard, Err: io.Discard})
			}()
			timer := <-clock.timers
			if signal {
				signals <- syscall.SIGTERM
			} else {
				cancel()
			}
			clock.advance(time.Minute)
			timer <- clock.Now()
			select {
			case code := <-ended:
				if code == 0 {
					t.Fatal("cancellation passed")
				}
			case <-clock.timers:
				t.Fatal("cancellation entered a hold")
			}
			select {
			case <-clock.timers:
				t.Fatal("cancellation entered a hold")
			default:
			}
		})
	}
}

func TestTimeoutHoldHardDeadlineWhilePaused(t *testing.T) {
	for _, kind := range []string{"workflow", "pod", "context"} {
		t.Run(kind, func(t *testing.T) {
			checkTimeoutHoldHardDeadline(t, kind)
		})
	}
}

func checkTimeoutHoldHardDeadline(t *testing.T, kind string) {
	t.Helper()
	clock := newHoldTestClock()
	root := holdTempDir(t)
	bound := clock.Now().Add(90 * time.Second)
	r := holdRuntime{root: root, timingRoot: t.TempDir(), now: clock.Now, after: clock.After, env: func(k string) string {
		if k == "ARGO_DEADLINE" && kind == "workflow" {
			return bound.Format(time.RFC3339Nano)
		}
		return ""
	}}
	if kind == "pod" {
		if err := os.WriteFile(filepath.Join(r.timingRoot, assistpatch.HoldDeadlineFile), []byte(bound.Format(time.RFC3339Nano)), 0444); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	if kind == "context" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, bound)
		defer cancel()
	}
	o := newHoldOwner(ctx, r, holdConfig{ttl: time.Minute, notice: time.Minute, uid: "uid"}, 124)
	o.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "readiness", Op: "offer"})
	o.mu.Lock()
	o.waitLocked(true)
	o.unlock()
	_, status, _, _ := o.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if status.RemainingMS != time.Minute.Milliseconds() {
		t.Fatal("wrong frozen countdown", status)
	}
	timer := o.expiryTimer()
	if clock.duration(timer) != 90*time.Second {
		t.Fatal("pause lost native bound", clock.duration(timer))
	}
	clock.advance(90 * time.Second)
	_, status, _, _ = o.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if status.Type != "closed" || status.RemainingMS != 0 {
		t.Fatal("frozen receipt exceeded native deadline", status)
	}
	if !o.expire() || o.timeLeft() != 0 {
		t.Fatal("paused hold exceeded native deadline")
	}
}

func TestTimeoutHoldEarlierAttemptReturnsToArgo(t *testing.T) {
	r, clock := portableTimeoutRuntime(t)
	env := r.env
	r.env = func(k string) string {
		if k == "OBERTH_HOLD_LIMIT" {
			return "1"
		}
		return env(k)
	}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	ended := make(chan int, 1)
	go func() {
		ended <- r.run(t.Context(), []string{"sh", "-c", "read line"}, HoldIO{In: read, Out: io.Discard, Err: io.Discard})
	}()
	timer := <-clock.timers
	clock.advance(time.Minute)
	timer <- clock.Now()
	select {
	case code := <-ended:
		if code != 124 {
			t.Fatal("early timeout changed native failure", code)
		}
	case <-clock.timers:
		t.Fatal("helper held before Argo's last attempt")
	}
	select {
	case <-clock.timers:
		t.Fatal("helper held before Argo's last attempt")
	default:
	}
}

func portableTimeoutRuntime(t *testing.T) (holdRuntime, *holdTestClock) {
	t.Helper()
	clock := newHoldTestClock()
	root := holdTempDir(t)
	timing := t.TempDir()
	writeTimeoutPodTime(t, timing, assistpatch.HoldStartFile, clock.Now())
	values := map[string]string{"OBERTH_HOLD_ATTEMPT": "0", "OBERTH_HOLD_LIMIT": "0", "OBERTH_HOLD_TTL": "60", "OBERTH_HOLD_NOTICE_TTL": "60", "OBERTH_HOLD_POD_UID": "uid", "OBERTH_HOLD_PROTOCOL": "3", "OBERTH_HOLD_DEADLINE_SECONDS": "60"}
	return holdRuntime{root: root, timingRoot: timing, socket: filepath.Join(root, "hold.sock"), listen: listenTestHoldSocket, env: func(k string) string { return values[k] }, now: clock.Now, after: clock.After, signals: make(chan os.Signal, 8)}, clock
}

func TestTimeoutHoldInvalidCommandDeadline(t *testing.T) {
	for _, raw := range []string{"-1", "0", "no", "9223372036854775807"} {
		t.Run(raw, func(t *testing.T) {
			r, _ := portableTimeoutRuntime(t)
			env := r.env
			r.env = func(k string) string {
				if k == "OBERTH_HOLD_DEADLINE_SECONDS" {
					return raw
				}
				return env(k)
			}
			if _, err := r.configuration(); err == nil {
				t.Fatal("invalid deadline accepted", raw)
			}
		})
	}
}

func TestTimeoutHoldOrdinaryFailureStaysInspectable(t *testing.T) {
	r, clock := portableTimeoutRuntime(t)
	log := &timeoutHoldLog{lines: make(chan string, 16)}
	ended := make(chan int, 1)
	go func() {
		ended <- r.run(t.Context(), []string{"sh", "-c", "exit 124"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: log})
	}()
	<-clock.timers
	log.await(t, "held for a fix")
	_, next := sendHold(t, r.socket, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	status := finalHold(t, next)
	raw, _ := json.Marshal(status)
	if status.Type != "held" || strings.Contains(string(raw), `"reason":"patch-only hold"`) {
		t.Fatal("exit 124 mistaken for timeout", status)
	}
	_, next = sendHold(t, r.socket, holdRequest{Version: holdProtocol, UID: "uid", Op: "release", Generation: 1})
	if f := finalHold(t, next); f.Type != "closed" {
		t.Fatal(f)
	}
	if code := <-ended; code != 124 {
		t.Fatal(code)
	}
}

func TestTimeoutHoldArmingScopes(t *testing.T) {
	for _, assist := range []bool{false, true} {
		leaf := wf.Template{Name: "leaf", ActiveDeadlineSeconds: new(intstr.FromInt(60)), Timeout: "2m", Container: &core.Container{Command: []string{"sh"}}}
		before := leaf.DeepCopy()
		if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, nativebinding.Preparation{Assist: assist}, admissioncontract.PlanEntry{HoldEligible: !assist}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, &leaf) {
			t.Fatal("unassisted or ineligible deadline changed", assist)
		}
	}
}

func TestTimeoutHoldCleanupFailureEndsHelper(t *testing.T) {
	timeoutHoldTemplate(t)
	r, clock := portableTimeoutRuntime(t)
	r.quiesce = func(context.Context) error { return errors.New("hold processes remain") }
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	ended := make(chan int, 1)
	go func() {
		ended <- r.run(t.Context(), []string{"sh", "-c", "read line"}, HoldIO{In: read, Out: io.Discard, Err: io.Discard})
	}()
	timer := <-clock.timers
	clock.advance(time.Minute)
	timer <- clock.Now()
	select {
	case code := <-ended:
		if code != 124 {
			t.Fatal(code)
		}
	case <-clock.timers:
		t.Fatal("cleanup failure created a hold")
	}
	select {
	case <-clock.timers:
		t.Fatal("cleanup failure created a hold")
	default:
	}
}
