package argojob

import (
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"syscall"
	"testing"
	"time"
)

func TestHoldPauseHasAbsoluteCap(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	clock.advance(4*time.Hour - time.Second)
	if o.timeLeft() != time.Second || o.expiryTimer() == nil {
		t.Fatal("paused hold has no bounded expiry", o.timeLeft())
	}
	clock.advance(time.Second)
	if !o.expire() {
		t.Fatal("paused hold survived the four-hour cap")
	}
}

func TestHoldRepeatedPausesCannotExtendCap(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	for i := 0; i < 4; i++ {
		o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
		clock.advance(time.Hour)
		o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "unpause", Generation: 1, OperationID: "siblings"})
	}
	if !o.expire() {
		t.Fatal("repeated pauses renewed the absolute cap")
	}
}

func TestHoldExpiryDoesNotCloseAcceptedRerun(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "queued"}[queued], func(t *testing.T) {
			checkAcceptedRerunExpiry(t, queued)
		})
	}
}

func checkAcceptedRerunExpiry(t *testing.T, queued bool) {
	t.Helper()
	r, clock := testHoldRuntime(t)
	output, writer := io.Pipe()
	defer output.Close()
	defer writer.Close()
	r.command = []string{"sh", "-c", "printf x; read answer; exit 0"}
	input, sender := io.Pipe()
	defer input.Close()
	defer sender.Close()
	r.commandEnv = controllertest.Environment()
	r.streams = HoldIO{In: input, Out: writer, Err: io.Discard}
	o, _ := startTestHoldOwner(t, r)
	_, frame, _, _ := o.admit(t.Context(), fixRequest(1, "cycle"))
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	if queued {
		clock.advance(20 * time.Minute)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	t.Cleanup(func() {
		o.mu.Lock()
		active := o.active
		o.mu.Unlock()
		if active != nil {
			_ = syscall.Kill(-active.Process.Pid, syscall.SIGKILL)
			o.awaitAuthored()
		}
	})
	o.mu.Lock()
	started := o.active != nil
	o.mu.Unlock()
	if !started {
		t.Fatal("accepted rerun was discarded at hold expiry")
	}
	if _, err := io.ReadFull(output, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if !queued {
		clock.advance(20 * time.Minute)
	}
	if o.expire() {
		t.Fatal("idle hold expiry closed an accepted rerun")
	}
	if _, err := io.WriteString(sender, "finish\n"); err != nil {
		t.Fatal(err)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	result := <-o.completed
	if !o.finishAuthored(t.Context(), result) || o.authoredExit() != 0 {
		t.Fatal("rerun lost its native result", result)
	}
}
