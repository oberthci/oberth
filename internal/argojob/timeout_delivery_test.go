package argojob

import (
	"bytes"
	"context"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/testwait"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTimeoutDeliveryExecutionBudget(t *testing.T) {
	for _, rerun := range []bool{false, true} {
		t.Run(map[bool]string{false: "original", true: "explicit rerun"}[rerun], func(t *testing.T) { checkDeliveryExecutionBudget(t, rerun) })
	}
}
func checkDeliveryExecutionBudget(t *testing.T, rerun bool) {
	r, clock := portableTimeoutRuntime(t)
	binary := filepath.Join(t.TempDir(), "oberth")
	// The supplied wrapper acknowledges only after delivery and actual Start.
	script := "#!/bin/sh\necho delivery-pending\nread line\nprintf '\\001' >&3\necho user-started\nread line\n"
	if err := testwait.WriteExecutable(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer write.Close()
	log := &timeoutHoldLog{lines: make(chan string, 16)}
	r.command = []string{binary, "secretstore", "exec", "--"}
	r.streams = HoldIO{In: input, Out: log, Err: log}
	ended := startTimeoutDelivery(t, r, rerun)
	log.await(t, "delivery-pending")
	var early chan time.Time
	select {
	case early = <-clock.timers:
		t.Error("delivery consumed the execution budget before user Start")
	default:
	}
	clock.advance(30 * time.Second)
	if _, err := io.WriteString(write, "complete\n"); err != nil {
		t.Fatal(err)
	}
	log.await(t, "user-started")
	if early == nil {
		select {
		case timer := <-clock.timers:
			if clock.duration(timer) != time.Minute {
				t.Error("actual user launch did not receive full N", clock.duration(timer))
			}
		case <-time.After(30 * time.Second):
			t.Fatal("actual user launch did not arm execution timer")
		}
	}
	if _, err := io.WriteString(write, "finish\n"); err != nil {
		t.Fatal(err)
	}
	if code := <-ended; code != 0 {
		t.Fatal("on-time command failed", code)
	}
}

func startTimeoutDelivery(t *testing.T, r holdRuntime, rerun bool) <-chan int {
	t.Helper()
	ended := make(chan int, 1)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if !rerun {
		go func() { ended <- r.run(ctx, r.command, r.streams) }()
		return ended
	}
	r.commandTimeout = time.Minute
	owner := newHoldOwner(ctx, r, holdConfig{uid: "uid", ttl: time.Minute, notice: time.Minute}, 124)
	t.Cleanup(owner.close)
	owner.startAuthored(ctx, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "resume", Op: "rerun"})
	go func() { ended <- (<-owner.completed).code }()
	return ended
}

func TestTimeoutDeliveryCutoffPropagation(t *testing.T) {
	r, clock := portableTimeoutRuntime(t)
	binary := filepath.Join(t.TempDir(), "oberth")
	if err := testwait.WriteExecutable(binary, []byte("#!/bin/sh\nprintf '%s' \"$OBERTH_HOLD_START_DEADLINE\"\nprintf '\\001' >&3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if code := r.run(t.Context(), []string{binary, "secretstore", "exec", "--"}, HoldIO{Out: &output, Err: io.Discard}); code != 0 {
		t.Fatal(code)
	}
	if want := clock.Now().Add(time.Minute).Format(time.RFC3339Nano); output.String() != want {
		t.Fatal("supplied wrapper lacks authenticated cutoff", output.String(), want)
	}
	r.commandEnv = []string{runtimeconfig.HoldStartDeadlineEnv + "=forged"}
	cmd, receipt, err := r.authoredCommand([]string{binary, "secretstore", "exec", "--"})
	if err != nil {
		t.Fatal(err)
	}
	defer receipt.close()
	for _, v := range cmd.Env {
		if strings.HasPrefix(v, runtimeconfig.HoldStartDeadlineEnv+"=") {
			t.Fatal("explicit rerun inherited original cutoff", v)
		}
	}
}

func TestTimeoutDeliveryFailedWrapperClosesReceipt(t *testing.T) {
	r, _ := portableTimeoutRuntime(t)
	binary := filepath.Join(t.TempDir(), "oberth")
	if err := testwait.WriteExecutable(binary, []byte("#!/bin/sh\nsleep 60 </dev/null >/dev/null 2>&1 &\nexit 42\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd, receipt, err := r.authoredCommand([]string{binary, "secretstore", "exec", "--"})
	if err != nil {
		t.Fatal(err)
	}
	defer receipt.close()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }()
	receipt.parentStarted()
	select {
	case result := <-r.commandResult(t.Context(), cmd, receipt):
		if result.code != 42 || receipt.started() {
			t.Fatal("failed wrapper became user execution", result.code, receipt.started())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("failed wrapper left receipt waiting on descendant")
	}
}

// Delivery time belongs to the reported duration whether or not the user command launched.
func TestTimeoutDeliveryCountsInRerunDuration(t *testing.T) {
	for _, launch := range []bool{false, true} {
		t.Run(map[bool]string{false: "delivery failed", true: "user command failed"}[launch], func(t *testing.T) {
			checkDeliveryRerunDuration(t, launch)
		})
	}
}

func checkDeliveryRerunDuration(t *testing.T, launch bool) {
	t.Helper()
	r, clock := portableTimeoutRuntime(t)
	binary := filepath.Join(t.TempDir(), "oberth")
	script := "#!/bin/sh\necho delivery-pending\nread line\nexit 7\n"
	if launch {
		script = "#!/bin/sh\necho delivery-pending\nread line\nprintf '\\001' >&3\necho user-started\nread line\nexit 7\n"
	}
	if err := testwait.WriteExecutable(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer write.Close()
	log := &timeoutHoldLog{lines: make(chan string, 16)}
	r.command = []string{binary, "secretstore", "exec", "--"}
	r.streams = HoldIO{In: input, Out: log, Err: log}
	r.commandTimeout = time.Minute
	owner := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: time.Minute, notice: time.Minute}, 124)
	t.Cleanup(owner.close)
	owner.startAuthored(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "resume", Op: "rerun"})
	log.await(t, "delivery-pending")
	clock.advance(30 * time.Second)
	if _, err := io.WriteString(write, "delivered\n"); err != nil {
		t.Fatal(err)
	}
	want := 30 * time.Second
	if launch {
		log.await(t, "user-started")
		awaitDeliveryCommandBudget(t, clock)
		clock.advance(5 * time.Second)
		want += 5 * time.Second
		if _, err := io.WriteString(write, "finish\n"); err != nil {
			t.Fatal(err)
		}
	}
	if result := <-owner.completed; result.code != 7 || result.duration != want || result.infrastructure == launch {
		t.Fatal("wrong rerun duration", result.code, result.duration, want, result.infrastructure)
	}
}

func awaitDeliveryCommandBudget(t *testing.T, clock *holdTestClock) {
	t.Helper()
	select {
	case timer := <-clock.timers:
		if clock.duration(timer) != time.Minute {
			t.Fatal("delivery spent the command budget", clock.duration(timer))
		}
	case <-time.After(30 * time.Second):
		t.Fatal("user launch did not arm the command budget")
	}
}
