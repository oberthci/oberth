package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	kexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/clock"
)

// Release-gate measurement: pod execs caused by one armed step whose command is
// still running (helper answers closed, readiness probe not passing).
func TestGateRunningArmedStepExecLoad(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	var calls atomic.Int64
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, _ = fmt.Fprintln(q.Err, `oberth-hold: {"t":"closed","reason":"hold owner unavailable","remedy":"Abandon the hold."}`)
		calls.Add(1)
		return kexec.CodeExitError{Err: errors.New("hold closed before failure"), Code: 122}
	}
	e := newTestExecutor(t, f.config)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if _, err := e.LiveHolds(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("GATE reads: 5 LiveHolds reads caused %d pod execs", calls.Load())
	if calls.Load() != 0 {
		t.Fatal("run reads executed in a Pod", calls.Load())
	}
	calls.Store(0)
	ctx, cancel := context.WithTimeout(t.Context(), 5500*time.Millisecond)
	defer cancel()
	_ = e.Run(ctx)
	t.Logf("GATE observer: %d pod execs in 5.5s for one running armed pod", calls.Load())
	if calls.Load() != 1 {
		t.Fatal("running armed Pod exceeded its discovery budget", calls.Load())
	}
}

func TestRunningArmedDiscoveryBudgetWithWatchEventsAndHeldSibling(t *testing.T) {
	for _, heldSibling := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "held sibling"}[heldSibling], func(t *testing.T) {
			f := liveResume(t)
			synctest.Test(t, func(t *testing.T) { checkArmedDiscoveryBudget(t, f, heldSibling) })
		})
	}
}

func checkArmedDiscoveryBudget(t *testing.T, f *liveResumeFixture, heldSibling bool) {
	nativeHeldSibling(t, f, "second")
	nativeHeldSibling(t, f, "third")
	siblings := f.config.Pods.(heldSiblings)
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects = append(cache.PodObjects, siblings.second, siblings.additional[0])
	for _, p := range cache.PodObjects {
		p.Status.ContainerStatuses[0].Ready = false
	}
	f.config.Now = clock.RealClock{}.Now
	calls := map[string]int{}
	var callsMu sync.Mutex
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "status" {
			callsMu.Lock()
			calls[q.Pod]++
			callsMu.Unlock()
		}
		if heldSibling && q.Pod == siblings.second.Name {
			return transport(ctx, q)
		}
		return absentHoldSocket()
	}
	e := newTestExecutor(t, f.config)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	defer cancel()
	r, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
	compositionOK(t, err)
	readDone := readObservedHolds(ctx, e, r)
	for range 120 {
		synctest.Wait()
		cache.Changed(f.request.Binding.Workflow.Name)
		synctest.Wait()
		<-time.After(time.Second)
	}
	compositionOK(t, <-readDone)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	heldPod := ""
	if heldSibling {
		heldPod = siblings.second.Name
	}
	checkDiscoveryCounts(t, calls, cache.PodObjects, heldPod)
	t.Logf("status execs per Pod over 120s: %v", calls)
}

func readObservedHolds(ctx context.Context, e *argojob.Executor, r stateport.Run) <-chan error {
	done := make(chan error, 1)
	go func() {
		for range 100 {
			if _, err := e.LiveHolds(ctx, r); err != nil {
				done <- err
				return
			}
			<-time.After(500 * time.Millisecond)
		}
		done <- nil
	}()
	return done
}

func checkDiscoveryCounts(t *testing.T, calls map[string]int, pods []*core.Pod, heldPod string) {
	t.Helper()
	for _, p := range pods {
		if p.Name == heldPod {
			if calls[p.Name] < 115 {
				t.Fatal("confirmed hold lost its one-second observation cadence", calls)
			}
			continue
		}
		// Eight probes at 0, 15, ... 105s; allow the exact 120s boundary.
		if calls[p.Name] < 8 || calls[p.Name] > 9 {
			t.Fatal("watch events or held sibling bypassed per-Pod pacing", calls)
		}
	}
}

func absentHoldSocket() error {
	return kexec.CodeExitError{Err: errors.New("hold closed before failure"), Code: 122}
}

func TestLiveHoldReadsNeverExecOrGetPods(t *testing.T) {
	for _, state := range []string{"held", "running", "unknown", "cold"} {
		t.Run(state, func(t *testing.T) {
			f := liveResume(t)
			transport := f.pods.ExecFunc
			calls := 0
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				calls++
				switch state {
				case "running":
					return absentHoldSocket()
				case "unknown":
					return errors.New("stream unavailable")
				}
				return transport(ctx, q)
			}
			e := newTestExecutor(t, f.config)
			if state != "cold" {
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			}
			before := calls
			f.pods.GetFunc = func() (*core.Pod, error) {
				t.Fatal("run read fetched a Pod")
				return nil, nil
			}
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			r.Admission.RunID = "" // Include list/history projections.
			for range 100 {
				rows, err := e.LiveHolds(t.Context(), r)
				compositionOK(t, err)
				checkObservedRead(t, rows, state)
			}
			if calls != before {
				t.Fatal("run reads executed in a Pod", calls-before)
			}
		})
	}
}

func checkObservedRead(t *testing.T, rows []model.LiveHold, state string) {
	t.Helper()
	switch state {
	case "held":
		checkListedHold(t, rows, "")
	case "running":
		if len(rows) != 0 {
			t.Fatal("negative receipt became a hold", rows)
		}
	default:
		if len(rows) != 1 || !rows[0].AvailabilityUnknown || rows[0].Actionable {
			t.Fatal("unobserved or unreadable Pod was certified held", rows)
		}
	}
}

func TestHoldDiscoveryMemoFencesAttemptsAndReadiness(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	p := f.pods.Object
	p.Status.ContainerStatuses[0].Ready = false
	calls := 0
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { calls++; return absentHoldSocket() }
	e := newTestExecutor(t, f.config)
	observe := func(want int) {
		t.Helper()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		if calls != want {
			t.Fatal("unexpected discovery count", calls, want)
		}
	}
	observe(1)
	now = now.Add(14 * time.Second)
	observe(1)
	p.Status.ContainerStatuses[0].Ready = true
	observe(2) // Ready bypasses the negative memo immediately.
	p.Status.ContainerStatuses[0].Ready = false
	observe(2)
	p.Status.ContainerStatuses[0].Ready = true
	observe(3)
	observe(4) // Ready Pods always bypass discovery pacing, including stale Ready.
	p.Status.ContainerStatuses[0].Ready = false
	observe(4)
	p.Status.ContainerStatuses[0].RestartCount++
	observe(5)
	p.UID = "replacement-uid"
	observe(6)
	now = now.Add(15 * time.Second)
	observe(7)
}

func TestHoldDiscoveryDoesNotDependOnReadinessChange(t *testing.T) {
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return absentHoldSocket() }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	f.pods.ExecFunc = transport
	now = now.Add(15 * time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	checkListedHold(t, rows, "")
}

func TestSiblingTransportFailureIsIsolatedInObservedHolds(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	f.config.Cache.(*fake.Cache).PodObjects = append(f.config.Cache.(*fake.Cache).PodObjects, f.config.Pods.(heldSiblings).second)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod == second.PodName {
			return errors.New("sibling stream unavailable")
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if len(rows) != 2 {
		t.Fatal("one sibling hid the run's holds", rows)
	}
	for _, h := range rows {
		if h.PodUID == second.PodUID {
			if !h.AvailabilityUnknown || h.Actionable {
				t.Fatal("failed sibling was not unknown", h)
			}
		} else {
			checkListedHold(t, []model.LiveHold{h}, "")
		}
	}
	f.pods.ExecFunc = siblingInspectionTransport(f.pods.ExecFunc)
	execActionableHold(t, f, e)
}

func TestSiblingTransportFailureDoesNotBlockPatchRead(t *testing.T) {
	f, _ := patchNative(t)
	second := nativeHeldSiblings(t, f)
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects = append(cache.PodObjects, f.config.Pods.(heldSiblings).second)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod == second.PodName {
			return errors.New("sibling stream unavailable")
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	if len(rows) != 2 || !rows[1].AvailabilityUnknown {
		t.Fatal("hold list failed to isolate the unreadable sibling", rows)
	}
	for _, step := range []string{"", f.request.Hold.Step} {
		patch, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: step})
		if err != nil || !strings.Contains(patch.Patch, "reviewable edit") || f.writes != 0 || f.dispatches != 0 {
			t.Fatal("sibling failure blocked healthy patch read or started work", patch, err)
		}
	}
}

func TestLiveHoldReadRejectsMemoAfterRestart(t *testing.T) {
	f := liveResume(t)
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	f.pods.Object.Status.ContainerStatuses[0].RestartCount++
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		t.Fatal("read probed the restarted Pod")
		return nil
	}
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if len(rows) != 1 || !rows[0].AvailabilityUnknown || rows[0].Generation != 0 || rows[0].Actionable {
		t.Fatal("restart retained authority from the previous main container", rows)
	}
}

func TestHoldDiscoveryBoundsSlowStatusExec(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	synctest.Test(t, func(t *testing.T) {
		wall := clock.RealClock{}.Now
		f.config.Now = wall
		calls := 0
		f.pods.ExecFunc = func(ctx context.Context, _ argojob.ExecRequest) error {
			calls++
			start := wall()
			<-ctx.Done()
			if elapsed := wall().Sub(start); elapsed != 2*time.Second {
				t.Errorf("discovery status exec held the observer for %s", elapsed)
			}
			return ctx.Err()
		}
		e := newTestExecutor(t, f.config)
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		if err := e.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatal("timed-out not-Ready pod bypassed its 15s cadence", calls)
		}
		r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		rows, err := e.LiveHolds(t.Context(), r)
		compositionOK(t, err)
		checkObservedRead(t, rows, "unknown")
	})
}
