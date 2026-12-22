package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"k8s.io/utils/clock"
)

func TestFailedRerunBecomesVisibleWithinTwoSeconds(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(fmt.Sprintf("ready=%t", ready), func(t *testing.T) {
			f := liveResume(t)
			f.pods.Object.Status.ContainerStatuses[0].Ready = ready
			synctest.Test(t, func(t *testing.T) {
				f.config.Now = clock.RealClock{}.Now
				generation := int64(1)
				var transportMu sync.Mutex
				transport := f.pods.ExecFunc
				f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
					transportMu.Lock()
					defer transportMu.Unlock()
					if q.Command[1] != "status" {
						return transport(ctx, q)
					}
					_, id := frameIdentity(q.Command)
					state := "held"
					if f.accepted {
						state = "rerunning"
					}
					_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
					return json.NewEncoder(q.Err).Encode(map[string]any{"t": state, "generation": generation, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "original_exit": 7})
				}
				e := newTestExecutor(t, f.config)
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- e.Run(ctx) }()
				defer cancel()
				synctest.Wait()
				compositionOK(t, e.HoldResume(ctx, f.request))
				<-time.After(1250 * time.Millisecond)
				synctest.Wait() // Observe the in-flight rerun without a Pod event.
				transportMu.Lock()
				generation, f.accepted = 2, false // The rerun failed; readiness is unchanged.
				transportMu.Unlock()
				failedAt := f.config.Now()
				<-time.After(time.Second)
				synctest.Wait()
				r, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
				compositionOK(t, err)
				rows, err := e.LiveHolds(ctx, r)
				compositionOK(t, err)
				if len(rows) != 1 || rows[0].State != "held" || rows[0].Generation != 2 || rows[0].AvailabilityUnknown || !rows[0].Actionable {
					t.Fatal("failed rerun's new hold remained invisible", rows)
				}
				t.Logf("new hold visible after %s without watch events", f.config.Now().Sub(failedAt))
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestReadyArmedPodDiscoversHoldWithoutWatchEvent(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = true
	synctest.Test(t, func(t *testing.T) {
		f.config.Now = clock.RealClock{}.Now
		transport := f.pods.ExecFunc
		var holding atomic.Bool
		f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
			if !holding.Load() {
				return absentHoldSocket()
			}
			return transport(ctx, q)
		}
		e := newTestExecutor(t, f.config)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		defer cancel()
		synctest.Wait()
		<-time.After(1250 * time.Millisecond)
		synctest.Wait()
		holding.Store(true)
		<-time.After(time.Second)
		synctest.Wait()
		r, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
		compositionOK(t, err)
		rows, err := e.LiveHolds(ctx, r)
		compositionOK(t, err)
		checkListedHold(t, rows, "")
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestHeldPodRetriesOneFailedStatusWithinTwoSeconds(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.Status.ContainerStatuses[0].Ready = false
	synctest.Test(t, func(t *testing.T) {
		f.config.Now = clock.RealClock{}.Now
		transport := f.pods.ExecFunc
		calls := 0
		f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
			if q.Command[1] == "status" {
				calls++
				if calls == 2 {
					return errors.New("one failed held status exec")
				}
			}
			return transport(ctx, q)
		}
		e := newTestExecutor(t, f.config)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		defer cancel()
		synctest.Wait()
		r, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
		compositionOK(t, err)
		<-time.After(time.Second)
		synctest.Wait()
		rows, err := e.LiveHolds(ctx, r)
		compositionOK(t, err)
		if len(rows) != 1 || !rows[0].AvailabilityUnknown {
			t.Fatal("failed probe did not become unknown", rows)
		}
		<-time.After(time.Second)
		synctest.Wait()
		rows, err = e.LiveHolds(ctx, r)
		compositionOK(t, err)
		checkListedHold(t, rows, "")
		if calls != 3 {
			t.Fatal("held probe recovery did not keep its cadence", calls)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
