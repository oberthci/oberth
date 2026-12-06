package gitcache_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"k8s.io/utils/clock"
)

// A pipeline binds a pin once per declaration (each template and artifact).
// With the producer's forge not answering its head read, the declarations of
// one admission wait for that read once, not once each: twelve declarations
// of the same producer share the production short wait before the recently
// refreshed cache decides them.
func TestPinDeclarationsShareOneWaitForAnUnansweredHeadRead(t *testing.T) {
	start := (clock.RealClock{}).Now()
	x := newPinFixture(t)
	var failures []string
	x.cfg.PreReceive = func(ctx context.Context, _ gitcache.ReceiveEvent, s *gitcache.ReceiveSource) error {
		for i := range 12 {
			if _, reachable, err := s.Pin(ctx, sourcecontract.Revision{Repository: pinnedWire, Commit: x.wire.Commit}); err != nil || !reachable {
				failures = append(failures, fmt.Sprint(i, reachable, err))
			}
		}
		if len(failures) > 0 {
			return fmt.Errorf("pins refused: %s", strings.Join(failures, "; "))
		}
		return nil
	}
	x.startProduction(t)
	x.forge.arm(t, "wire")
	var diagnostics strings.Builder
	r := gateReceive(x.f)
	r.AlwaysRun = true
	r.Input = receiveRefInput(t, x.f, gitcache.RefUpdate{Ref: "refs/heads/land/oberth-v030", NewSHA: x.f.Commit})
	r.Output, r.Diagnostics = io.Discard, &diagnostics
	r.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		return gitcache.ReceiveFeedback{}, nil
	}
	if err := x.c.Receive(t.Context(), r); err != nil {
		t.Fatalf("a push with many declarations of one silent producer was refused: %v\n%s", err, diagnostics.String())
	}
	if elapsed := (clock.RealClock{}).Since(start); elapsed >= 35*time.Second {
		t.Fatalf("production-default cached-pin test exceeded 35s: %s", elapsed)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	var waited time.Duration
	for _, line := range x.logs {
		if _, value, ok := strings.Cut(line, "head_wait="); ok {
			duration, err := time.ParseDuration(value)
			if err != nil {
				t.Fatal(err)
			}
			waited += duration
		}
	}
	// The wait's deadline is set before its stopwatch starts, so the logged
	// wait can fall just short of CachedHeadWait on a loaded host.
	if waited < gitport.CachedHeadWait-500*time.Millisecond || waited > gitport.CachedHeadWait+5*time.Second {
		t.Fatalf("eligible cached pins consumed the live forge wait: %s", waited)
	}
}
