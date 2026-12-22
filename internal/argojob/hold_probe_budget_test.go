package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	core "k8s.io/api/core/v1"
	"k8s.io/utils/clock"
)

func armedProbeFixture(t *testing.T, count int) *liveResumeFixture {
	t.Helper()
	f := liveResume(t)
	for i := 1; i < count; i++ {
		nativeHeldSibling(t, f, fmt.Sprintf("sibling-%d", i))
	}
	if count > 1 {
		p := f.config.Pods.(heldSiblings)
		cache := f.config.Cache.(*fake.Cache)
		cache.PodObjects = append(cache.PodObjects, p.second)
		cache.PodObjects = append(cache.PodObjects, p.additional...)
	}
	return f
}

type probeBudgetCache struct {
	argojob.Cache
	other *wf.Workflow
}

func (c probeBudgetCache) Workflow(name string) (*wf.Workflow, bool) {
	if name == c.other.Name {
		return c.other.DeepCopy(), true
	}
	return c.Cache.Workflow(name)
}

func (c probeBudgetCache) Pods(name string) []*core.Pod {
	if name == c.other.Name {
		return nil
	}
	return c.Cache.Pods(name)
}

func otherProbeRun(t *testing.T, f *liveResumeFixture) (nativebinding.RunBinding, *wf.Workflow) {
	t.Helper()
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	view := r.Admission.Clone()
	view.RunID = "run-0000000000000002"
	prepared, err := admissioncontract.Seal(view)
	compositionOK(t, err)
	r.ID, r.Admission = view.RunID, prepared.View()
	r.Origin.WorkflowName, r.Origin.WorkflowUID = "", ""
	owner.SeedRun(r)
	workflows := &fake.Workflows{}
	config := f.config
	config.Workflows = workflows
	b, err := newTestExecutor(t, config).Create(t.Context(), prepared)
	compositionOK(t, err)
	workflows.Object.Status.Phase = wf.WorkflowRunning
	return b, workflows.Object
}

func TestHoldProbeBatchBoundsObservationOfAnotherRun(t *testing.T) {
	for _, timeout := range []time.Duration{30 * time.Second, 350 * time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			f := armedProbeFixture(t, 8)
			other, w := otherProbeRun(t, f)
			f.config.Cache = probeBudgetCache{Cache: f.config.Cache, other: w}
			synctest.Test(t, func(t *testing.T) { checkHoldProbeBatchBound(t, f, other, timeout) })
		})
	}
}

func checkHoldProbeBatchBound(t *testing.T, f *liveResumeFixture, other nativebinding.RunBinding, timeout time.Duration) {
	t.Helper()
	wall := clock.RealClock{}.Now
	f.config.Now, f.config.ObservationTimeout = wall, timeout
	var active, calls atomic.Int32
	durations := make(chan time.Duration, 8)
	f.pods.ExecFunc = func(ctx context.Context, _ argojob.ExecRequest) error {
		started := wall()
		if n := active.Add(1); n > 4 {
			t.Errorf("unbounded status concurrency: %d", n)
		}
		defer active.Add(-1)
		calls.Add(1)
		<-ctx.Done()
		durations <- wall().Sub(started)
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start, observed := wall(), time.Time{}
	owner := f.config.Runs.(*statefake.Runs)
	f.config.Progress = &progressProbe{Runs: owner, save: func(ctx context.Context, id string, p stateport.Progress) error {
		err := owner.SaveProgress(ctx, id, p)
		if id == other.RunID {
			if err != nil {
				t.Errorf("another run could not save its observation: %v", err)
			}
			observed = wall()
			cancel()
		}
		return err
	}}
	e := newTestExecutor(t, f.config)
	// Put the armed run first regardless of the recovery page's row order.
	cache := f.config.Cache.(probeBudgetCache).Cache.(*fake.Cache)
	cache.Changed(f.request.Binding.Workflow.Name)
	compositionOK(t, e.RecoverChildrenForTest(ctx))
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	limit := min(2*time.Second, timeout)
	bound := 2 * limit // Stop starting at the budget, then join each running exec.
	if observed.IsZero() || observed.Sub(start) > bound {
		t.Fatalf("another run waited %s for eight hanging probes; bound %s", observed.Sub(start), bound)
	}
	if calls.Load() != 4 || active.Load() != 0 {
		t.Fatal("batch did not bound or join its workers", calls.Load(), active.Load())
	}
	for len(durations) > 0 {
		if elapsed := <-durations; elapsed != limit {
			t.Errorf("hung exec did not get its independent %s limit: %s", limit, elapsed)
		}
	}
	t.Logf("another run observed after %s with eight hanging execs (bound %s)", observed.Sub(start), bound)
}

func TestHoldProbeFailureBackoffAndSuccessReset(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	var attempts []time.Time
	failing := true
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		attempts = append(attempts, now)
		if failing {
			return errors.New("status stream unavailable")
		}
		return absentHoldSocket()
	}
	e := newTestExecutor(t, f.config)
	for second := 0; second <= 46; second++ {
		now = compositionClock().Add(time.Duration(second) * time.Second)
		// Watch bursts, including stale Ready, must respect failure backoff.
		for range 3 {
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		}
	}
	want := []int{0, 1, 3, 7, 15, 30, 45}
	var got []int
	for _, at := range attempts {
		got = append(got, int(at.Sub(compositionClock())/time.Second))
	}
	if !slices.Equal(got, want) {
		t.Fatal("failed Ready pod did not back off exponentially to 15s", got, want)
	}
	failing = false
	for _, second := range []int{60, 61, 62} {
		now = compositionClock().Add(time.Duration(second) * time.Second)
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	}
	failing = true
	now = now.Add(time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	now = now.Add(time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if len(attempts) != len(want)+5 {
		t.Fatal("successful exec did not reset failure backoff", attempts)
	}
}

func TestHoldProbeBackoffKeepsHealthyHeldSiblingAtOneSecond(t *testing.T) {
	f := armedProbeFixture(t, 2)
	sibling := f.config.Pods.(heldSiblings).second
	synctest.Test(t, func(t *testing.T) {
		f.config.Now = clock.RealClock{}.Now
		var failures, held atomic.Int32
		f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
			if q.Pod == sibling.Name {
				failures.Add(1)
				return errors.New("sibling status unavailable")
			}
			if q.Command[1] == "status" {
				generation := held.Add(1)
				_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":%d,\"heldSince\":%[2]q,\"offered_at\":%[2]q,\"ttl\":1200,\"remaining_ms\":60000}\n", generation, f.request.Hold.HeldSince.Format(time.RFC3339))
				return err
			}
			return nil
		}
		e := newTestExecutor(t, f.config)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		r, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
		compositionOK(t, err)
		for second := 0; second <= 8; second++ {
			synctest.Wait()
			rows, err := e.LiveHolds(ctx, r)
			compositionOK(t, err)
			checkProbeHeldGeneration(t, rows, int64(second+1))
			if second < 8 {
				<-time.After(time.Second)
			}
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if failures.Load() != 4 || held.Load() != 9 {
			t.Fatal("failed sibling bypassed backoff or delayed held sibling", failures.Load(), held.Load())
		}
	})
}

func checkProbeHeldGeneration(t *testing.T, rows []model.LiveHold, want int64) {
	t.Helper()
	index := slices.IndexFunc(rows, func(h model.LiveHold) bool { return h.NodeID == "held" })
	if len(rows) != 2 || index < 0 {
		t.Fatal("healthy held pod was not visible", rows)
	}
	if h := rows[index]; h.Generation != want || h.AvailabilityUnknown {
		t.Fatal("healthy held pod lost its one-second cadence", want, h)
	}
}

func TestHoldProbeHungPodBacksOffAndClearsHeldState(t *testing.T) {
	f := liveResume(t)
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		f.config.Now = wall
		start := wall()
		transport := f.pods.ExecFunc
		var hung atomic.Bool
		attempts := make(chan int, 64)
		f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
			if !hung.Load() {
				return transport(ctx, q)
			}
			attempts <- int(wall().Sub(start) / time.Second)
			<-ctx.Done()
			return ctx.Err()
		}
		e := newTestExecutor(t, f.config)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}()
		synctest.Wait()
		r, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
		compositionOK(t, err)
		rows, err := e.LiveHolds(ctx, r)
		compositionOK(t, err)
		checkObservedRead(t, rows, "held")
		hung.Store(true)
		for second := 1; second <= 60; second++ {
			<-time.After(time.Second)
			synctest.Wait()
			before := len(attempts)
			rows, err = e.LiveHolds(ctx, r)
			compositionOK(t, err)
			if second >= 3 {
				checkHungProbeReceipt(t, rows)
			}
			if len(attempts) != before {
				t.Fatal("cached read executed a hung probe", before, len(attempts))
			}
		}
		want := []int{1, 4, 8, 14, 24, 41, 58}
		var got []int
		for len(attempts) > 0 {
			got = append(got, <-attempts)
		}
		if !slices.Equal(got, want) {
			t.Fatal("hung Ready pod did not back off to 15s between completed attempts", got, want)
		}
	})
}

func checkHungProbeReceipt(t *testing.T, rows []model.LiveHold) {
	t.Helper()
	if len(rows) != 1 || !rows[0].AvailabilityUnknown || rows[0].Actionable || rows[0].State == "held" || rows[0].Generation != 0 {
		t.Error("timed-out pod retained its held receipt", rows)
	}
}
