package argojob

import (
	"bufio"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func releaseRequest(generation int64) holdRequest {
	return holdRequest{Version: holdProtocol, Op: "release", UID: "uid", Generation: generation, OperationID: "abandon"}
}
func TestAssistAbandonQueuedRerun(t *testing.T) {
	r, _ := testHoldRuntime(t)
	marker := filepath.Join(r.root, "ran")
	r.command = []string{"sh", "-c", `printf ran > "$1"`, "sh", marker}
	r.commandEnv = controllertest.Environment()
	r.streams = HoldIO{Out: io.Discard, Err: io.Discard}
	o, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, fixRequest(1, "cycle-1"))
	if f := next(); f.Type != "rerunning" {
		t.Fatal(f)
	}
	_, next = sendHold(t, socket, releaseRequest(1))
	assertReleaseFrame(t, next())
	o.startAuthored(t.Context(), <-o.dispatch)
	o.mu.Lock()
	active := o.active
	receipt := o.results[1]
	closed := o.closed
	o.mu.Unlock()
	if active != nil {
		<-o.completed
		t.Fatal("queued command started after acknowledged abandon")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) || !closed || receipt.Outcome != "abandoned" || receipt.OperationID != "cycle-1" {
		t.Fatal("release did not close queued operation", receipt, closed, err)
	}
}
func TestAssistAbandonActiveRerun(t *testing.T) {
	r, _ := testHoldRuntime(t)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	marker := filepath.Join(r.root, "ran")
	r.command = []string{"sh", "-c", `printf 'started\n'; kill -STOP $$; printf ran > "$1"`, "sh", marker}
	r.commandEnv = controllertest.Environment()
	r.streams = HoldIO{Out: writer, Err: io.Discard}
	o, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, fixRequest(1, "cycle-1"))
	if f := next(); f.Type != "rerunning" {
		t.Fatal(f)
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
	if line, err := bufio.NewReader(reader).ReadString('\n'); err != nil || line != "started\n" {
		t.Fatal("authored command did not start", line, err)
	}
	_, next = sendHold(t, socket, releaseRequest(1))
	assertReleaseFrame(t, next())
	o.mu.Lock()
	done := o.activeDone
	receipt := o.results[1]
	o.mu.Unlock()
	select {
	case <-done:
	default:
		t.Fatal("release acknowledged a running authored command")
	}
	if !o.finishAuthored(t.Context(), <-o.completed) || o.authoredExit() != 7 || receipt.Outcome != "abandoned" {
		t.Fatal("abandoned command reheld or replaced its failure", receipt)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("authored command continued after release", err)
	}
}
func assertReleaseFrame(t *testing.T, f holdFrame) {
	t.Helper()
	if f.Type != "closed" || f.Generation != 1 || f.OperationID != "abandon" {
		t.Fatal("release acknowledged another operation", f)
	}
}
func TestAssistAbandonRejectsStaleGeneration(t *testing.T) {
	o, socket, _ := testHoldOwner(t)
	_, next := sendHold(t, socket, fixRequest(1, "cycle-1"))
	if next().Type != "rerunning" {
		t.Fatal("rerun not queued")
	}
	_, next = sendHold(t, socket, releaseRequest(2))
	if f := next(); f.Type != "refused" || f.OperationID != "abandon" {
		t.Fatal("stale release closed current generation", f)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || o.rerun == nil {
		t.Fatal("stale release changed command ownership")
	}
}
