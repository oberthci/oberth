package argojob

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	argosync "github.com/argoproj/argo-workflows/v4/workflow/sync"
)

func TestDefaultAssistHoldExpiresAndFreesRunSlot(t *testing.T) {
	r, clock := testHoldRuntime(t)
	slots := argosync.NewMultiThrottler(1, 0, func(string) {})
	slots.Add("runs/held", 0, clock.Now())
	slots.Add("runs/next", 0, clock.Now())
	if !slots.Admit("runs/held") || slots.Admit("runs/next") {
		t.Fatal("held workflow did not occupy the only run slot")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	ended := make(chan int, 1)
	go func() {
		ended <- r.dispatch(ctx, []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: diagnostic})
	}()
	timer := <-clock.timers
	<-diagnostic.ready
	_, next := sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if frame := finalHold(t, next); frame.Type != "held" || frame.TTL != 1200 || clock.duration(timer) != 1200*time.Second {
		t.Fatal("default hold lost its bounded lifetime", frame, clock.duration(timer))
	}
	clock.advance(1199 * time.Second)
	select {
	case code := <-ended:
		t.Fatal("default hold expired early", code)
	default:
	}
	if slots.Admit("runs/next") {
		t.Fatal("live hold released the run slot")
	}
	clock.advance(time.Second)
	timer <- clock.Now()
	assertExpiredHold(t, r, ended)
	// The native controller removes a completed Workflow from its run throttle.
	slots.Remove("runs/held")
	if !slots.Admit("runs/next") {
		t.Fatal("expired default hold kept the next workflow from its slot")
	}
}
