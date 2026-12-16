package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"k8s.io/utils/clock"
)

func TestHoldPublicationConcurrentReadsDuringSlowSibling(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		for _, hung := range []bool{false, true} {
			t.Run(fmt.Sprintf("refresh=%t/hung=%t", refresh, hung), func(t *testing.T) {
				f := armedProbeFixture(t, 2)
				synctest.Test(t, func(t *testing.T) { checkHoldPublication(t, f, refresh, hung) })
			})
		}
	}
}

func checkHoldPublication(t *testing.T, f *liveResumeFixture, refresh, hung bool) {
	t.Helper()
	f.config.Now = clock.RealClock{}.Now
	e := newTestExecutor(t, f.config)
	if refresh {
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	}
	sibling := f.config.Pods.(heldSiblings).second.Name
	transport := actionableTransport(f, 2)
	var calls atomic.Int32
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		calls.Add(1)
		if q.Command[1] == "status" {
			delay := 900 * time.Millisecond
			if q.Pod == sibling {
				delay = 1900 * time.Millisecond
				if hung {
					delay = 10 * time.Second
				}
			}
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return transport(ctx, q)
	}
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	<-time.After(time.Second)
	synctest.Wait()
	checkConcurrentHoldReads(t, e, r)
	if calls.Load() != 2 {
		t.Fatal("cached reads executed additional probes", calls.Load())
	}
	<-time.After(500 * time.Millisecond)
	synctest.Wait()
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	checkPublishedHolds(t, rows, hung)
}

func checkConcurrentHoldReads(t *testing.T, e *argojob.Executor, r stateport.Run) {
	t.Helper()
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for range 5 {
				rows, err := e.LiveHolds(t.Context(), r)
				if err != nil {
					t.Error(err)
					return
				}
				for _, h := range rows {
					if h.State == "held" && !h.Actionable && h.Reason == "" {
						t.Error("published held receipt before actionability was computed", h)
					}
				}
				<-time.After(100 * time.Millisecond)
			}
		})
	}
	readers.Wait()
}

func checkPublishedHolds(t *testing.T, rows []model.LiveHold, hung bool) {
	t.Helper()
	if len(rows) != 2 {
		t.Fatal("publication lost a hold candidate", rows)
	}
	for _, h := range rows {
		if hung && h.AvailabilityUnknown {
			if h.Actionable || h.Reason == "" {
				t.Error("hung sibling lost its unavailability reason", h)
			}
			continue
		}
		if h.State != "held" || !h.Actionable || h.Reason != "" || h.Generation != 2 {
			t.Error("completed observation did not publish actionable generation", h)
		}
	}
}
