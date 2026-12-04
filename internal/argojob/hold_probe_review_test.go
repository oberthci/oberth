package argojob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/clock"
)

type reviewProbePods struct {
	Pods
	exec func(context.Context, ExecRequest) error
}

func (p *reviewProbePods) Exec(ctx context.Context, q ExecRequest) error { return p.exec(ctx, q) }

func (*reviewProbePods) Get(ctx context.Context, name string, options meta.GetOptions) (*core.Pod, error) {
	return (&identityProbePods{uid: name}).Get(ctx, name, options)
}

func (*reviewProbePods) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(ownerLogLine("oberth-hold-owner pid=1 start=1\n"))), nil
}

func reviewProbe(index int, ready bool) holdProbe {
	name := fmt.Sprintf("pod-%d", index)
	return holdProbe{index: index, key: holdPodKey{uid: name}, observation: holdObservation{
		workflow: "workflow", ready: ready,
		hold: model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", NodeID: name, PodUID: name}, PodName: name},
	}}
}

func reviewProbeExecutor(t *testing.T, pods *reviewProbePods, now func() time.Time) *Executor {
	t.Helper()
	e := newExecutor(Config{Pods: pods, Now: now})
	t.Cleanup(e.queue.ShutDown)
	return e
}

func TestHoldProbeFailedNotReadyBecomesReadyWithinSecond(t *testing.T) {
	for _, failures := range []int{1, 4} {
		t.Run(fmt.Sprint(failures), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkReviewReadyTransition(t, failures) })
		})
	}
}

func checkReviewReadyTransition(t *testing.T, failures int) {
	t.Helper()
	now := clock.RealClock{}.Now
	calls := 0
	pods := &reviewProbePods{exec: func(context.Context, ExecRequest) error {
		calls++
		if calls <= failures {
			return errors.New("stream failed before Ready")
		}
		return kexec.CodeExitError{Code: 122}
	}}
	e := reviewProbeExecutor(t, pods, now)
	p := reviewProbe(0, false)
	for i := 0; i < failures; i++ {
		if i > 0 {
			<-time.After(15 * time.Second)
		}
		e.discoverHold(t.Context(), t.Context(), p.observation, p.key)
	}
	<-time.After(500 * time.Millisecond)
	p.observation.ready = true
	e.discoverHold(t.Context(), t.Context(), p.observation, p.key)
	if calls != failures {
		t.Fatal("Ready transition bypassed short failure backoff", calls)
	}
	<-time.After(500 * time.Millisecond)
	h := e.discoverHold(t.Context(), t.Context(), p.observation, p.key)
	if calls != failures+1 || h.AvailabilityUnknown {
		t.Fatal("Ready pod retained the old 15s failure deadline", calls, h)
	}
}

func TestHoldProbeSharedBudgetDoesNotChangeFailureState(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkReviewSharedCutoff(t, delay) })
		})
	}
}

func checkReviewSharedCutoff(t *testing.T, delay time.Duration) {
	t.Helper()
	now := clock.RealClock{}.Now
	pods := &reviewProbePods{exec: func(ctx context.Context, _ ExecRequest) error {
		<-ctx.Done()
		<-time.After(delay)
		return ctx.Err()
	}}
	e := reviewProbeExecutor(t, pods, now)
	p := reviewProbe(0, true)
	memo := p.observation
	memo.active, memo.backoff, memo.next = true, 2*time.Second, now().Add(-time.Second)
	memo.hold.State, memo.hold.Generation = "held", 7
	e.holdObservations[p.key] = memo
	ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
	defer cancel()
	h := e.discoverHold(ctx, ctx, p.observation, p.key)
	got := e.holdObservations[p.key]
	if got.backoff != memo.backoff || !got.next.Equal(memo.next) || !reflect.DeepEqual(h, memo.hold) {
		t.Fatal("shared cutoff changed a pod's failure state, due time or receipt", got, memo, h)
	}
}

func TestHoldProbeOwnTimeoutClearsHeldState(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkReviewOwnTimeout(t, delay) })
		})
	}
}

func checkReviewOwnTimeout(t *testing.T, delay time.Duration) {
	t.Helper()
	now := clock.RealClock{}.Now
	pods := &reviewProbePods{exec: func(ctx context.Context, _ ExecRequest) error {
		<-ctx.Done()
		<-time.After(delay)
		return ctx.Err()
	}}
	e := reviewProbeExecutor(t, pods, now)
	p := reviewProbe(0, true)
	memo := p.observation
	memo.active, memo.backoff, memo.next = true, 2*time.Second, now().Add(-time.Second)
	memo.hold.State, memo.hold.Generation = "held", 7
	e.holdObservations[p.key] = memo
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	h := e.discoverHold(ctx, ctx, p.observation, p.key)
	got := e.holdObservations[p.key]
	if got.backoff != 4*time.Second || !got.next.Equal(got.probed.Add(got.backoff)) {
		t.Error("own timeout did not increase failure backoff", got)
	}
	if !h.AvailabilityUnknown || h.State == "held" || h.Actionable || h.Generation != 0 {
		t.Error("own timeout retained stale held state", h)
	}
}

func TestHoldProbeSkippedPodsRunInNextCycle(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(fmt.Sprint(known), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkReviewProbeFairness(t, known) })
		})
	}
}

func checkReviewProbeFairness(t *testing.T, known bool) {
	t.Helper()
	var mu sync.Mutex
	calls := map[string]int{}
	seeding := known
	pods := &reviewProbePods{exec: func(ctx context.Context, q ExecRequest) error {
		if seeding {
			return kexec.CodeExitError{Code: 122}
		}
		mu.Lock()
		calls[q.Pod]++
		mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}}
	e := reviewProbeExecutor(t, pods, clock.RealClock{}.Now)
	probes := make([]holdProbe, 8)
	for i := range probes {
		probes[i] = reviewProbe(i, !known)
	}
	if known {
		for _, p := range probes {
			e.discoverHold(t.Context(), t.Context(), p.observation, p.key)
			<-time.After(time.Millisecond)
		}
		<-time.After(15 * time.Second)
	}
	seeding = false
	previousSkipped := map[string]int{}
	for cycle := 0; cycle < 3; cycle++ {
		before := maps.Clone(calls)
		// Rebuild scheduling metadata just as discoverHolds does each cycle.
		for i := range probes {
			probes[i].next = e.holdObservations[probes[i].key].next
		}
		ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
		e.probeHolds(ctx, make([]model.LiveHold, 8), probes)
		cancel()
		mu.Lock()
		previousSkipped = checkReviewProbeCycle(t, calls, before, previousSkipped)
		if cycle == 1 && len(calls) != 8 {
			t.Errorf("skipped pods were not attempted in the next cycle: %v", calls)
		}
		mu.Unlock()
	}
}

func checkReviewProbeCycle(t *testing.T, calls, before, skipped map[string]int) map[string]int {
	t.Helper()
	total := 0
	for _, count := range calls {
		total += count
	}
	for _, count := range before {
		total -= count
	}
	if total != 4 {
		t.Errorf("cycle backed off pods cut off or skipped by the preceding budget: %v -> %v", before, calls)
	}
	for pod, count := range skipped {
		if calls[pod] <= count {
			t.Errorf("%s skipped in preceding cycle was not probed: %v", pod, calls)
		}
	}
	skipped = map[string]int{}
	for i := 0; i < 8; i++ {
		pod := fmt.Sprintf("pod-%d", i)
		if calls[pod] == before[pod] {
			skipped[pod] = calls[pod]
		}
	}
	return skipped
}

func TestHoldProbeNewlyHeldPrecedesEightHangingPods(t *testing.T) {
	for _, state := range []string{"ready", "held", "rerunning"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkReviewHoldPriority(t, state) })
		})
	}
}

func checkReviewHoldPriority(t *testing.T, state string) {
	t.Helper()
	now := clock.RealClock{}.Now
	seen := make(chan time.Time, 1)
	pods := &reviewProbePods{exec: func(ctx context.Context, q ExecRequest) error {
		if q.Pod == "pod-8" {
			seen <- now()
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"owner\":{\"pid\":1,\"start\":1},\"t\":\"held\",\"generation\":1,\"heldSince\":%q,\"ttl\":1200,\"remaining_ms\":60000}\n", now().Format(time.RFC3339))
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	e := reviewProbeExecutor(t, pods, now)
	probes := make([]holdProbe, 9)
	for i := range probes {
		p := reviewProbe(i, false)
		memo := p.observation
		memo.next = now().Add(-15 * time.Second)
		if i == 8 {
			memo.next = now().Add(14 * time.Second)
			p.observation.ready = state == "ready"
			if state != "ready" {
				memo.hold.State, memo.active = state, true
			}
		}
		e.holdObservations[p.key] = memo
		p.next = memo.next
		probes[i] = p
	}
	key := probes[8].key
	start := now()
	done := make(chan struct{})
	go func() { e.probeHolds(t.Context(), make([]model.LiveHold, 9), probes); close(done) }()
	<-time.After(time.Second)
	select {
	case at := <-seen:
		if at.Sub(start) > time.Second {
			t.Error("held pod waited behind overdue hanging pods", at.Sub(start))
		}
	default:
		t.Error("newly held pod was not probed within 1s with eight hanging pods")
	}
	e.holdMu.Lock()
	h := e.holdObservations[key].hold
	e.holdMu.Unlock()
	if h.Generation != 1 || h.AvailabilityUnknown {
		t.Error("new hold was not visible within 1s", h)
	}
	<-done
}
