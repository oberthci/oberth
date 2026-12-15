package service_test

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestWaitRechecksUnusableHoldWithoutStoredChange(t *testing.T) {
	for _, until := range []string{"held", "any"} {
		t.Run(until, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := heldFixture(t)
				h := fixtureHold(runID)
				h.Actionable, h.Reason = false, "run is still finishing"
				f.holds.setLive(runID, []model.LiveHold{h})
				done := make(chan waitOutcome, 1)
				go func() {
					r, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: until}, time.Minute)
					done <- waitOutcome{r, err}
				}()
				synctest.Wait()
				time.Sleep(2500 * time.Millisecond) //nolint:forbidigo // synctest owns this clock.
				synctest.Wait()
				select {
				case out := <-done:
					t.Fatal("unusable hold ended wait", out)
				default:
				}
				h.Actionable, h.Reason = true, ""
				f.holds.setLive(runID, []model.LiveHold{h})
				time.Sleep(time.Second) //nolint:forbidigo // synctest owns this clock.
				synctest.Wait()
				select {
				case out := <-done:
					if out.err != nil || out.result.TimedOut || out.result.Run == nil || out.result.Run.DisplayReason != "held for a fix" {
						t.Fatal("usable hold was not delivered", out)
					}
				default:
					t.Fatal("wait missed newly usable hold")
				}
			})
		})
	}
}

func TestWaitWithoutUnusableHoldDoesNotPoll(t *testing.T) {
	for _, mode := range []string{"no hold", "any without hold", "unknown", "rerunning", "old run", "no generation", "finished wait"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkWaitDoesNotPoll(t, mode) })
		})
	}
}

func checkWaitDoesNotPoll(t *testing.T, mode string) {
	t.Helper()
	f := heldFixture(t)
	h := waitEligibilityHold(fixtureHold(runID), mode)
	until := "held"
	if mode == "finished wait" {
		until, h.Actionable = "finished", false
	}
	rows := []model.LiveHold{h}
	if mode == "no hold" || mode == "any without hold" {
		rows = nil
	}
	if mode == "any without hold" {
		until = "any"
	}
	var holdReads atomic.Int64
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		holdReads.Add(1)
		return rows, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan waitOutcome, 100)
	for range 100 {
		go func() {
			r, err := f.s.Wait(ctx, caller(), viewQuery{ID: runID, Until: until}, time.Minute)
			done <- waitOutcome{r, err}
		}()
	}
	synctest.Wait()
	before := f.store.Calls()
	beforeHolds := holdReads.Load()
	time.Sleep(10 * time.Second) //nolint:forbidigo // synctest owns this clock.
	synctest.Wait()
	after := f.store.Calls()
	if !reflect.DeepEqual(before, after) || holdReads.Load() != beforeHolds || len(done) != 0 {
		t.Fatal("idle waits added reads or ended early", before, after, len(done))
	}
	t.Logf("100 waiters, 10 seconds: RunState reads=%d; hold reads=%d; all additional store calls=0", after["RunState"]-before["RunState"], holdReads.Load()-beforeHolds)
	cancel()
	for range 100 {
		<-done
	}
}

func TestWaitUnusableHoldStaysPendingUntilTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.Actionable, h.Reason = false, "run is still finishing"
		reads := 0
		f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			reads++
			return []model.LiveHold{h}, nil
		}
		start := time.Now() //nolint:forbidigo // synctest owns this clock.
		out, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, 4*time.Second)
		if err != nil || !out.TimedOut || time.Since(start) != 4*time.Second || reads < 5 { //nolint:forbidigo // synctest owns this clock.
			t.Fatal("unusable hold did not stay pending through rechecks", out, err, time.Since(start), reads) //nolint:forbidigo // synctest owns this clock.
		}
	})
}

func TestWaitStopsRecheckingWhenHoldDisappears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.Actionable, h.Reason = false, "starting"
		f.holds.setLive(runID, []model.LiveHold{h})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan waitOutcome, 1)
		go func() {
			r, err := f.s.Wait(ctx, caller(), viewQuery{ID: runID, Until: "held"}, time.Minute)
			done <- waitOutcome{r, err}
		}()
		synctest.Wait()
		f.holds.setLive(runID, nil)
		time.Sleep(time.Second) //nolint:forbidigo // synctest owns this clock.
		synctest.Wait()
		before := f.store.Calls()
		time.Sleep(10 * time.Second) //nolint:forbidigo // synctest owns this clock.
		synctest.Wait()
		if !reflect.DeepEqual(before, f.store.Calls()) || len(done) != 0 {
			t.Fatal("wait kept polling after its hold disappeared", before, f.store.Calls())
		}
		cancel()
		<-done
	})
}

func TestWaitRecheckedHoldReauthorizesBeforeDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.Actionable, h.Reason = false, "starting"
		reads := 0
		f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			reads++
			if reads == 2 {
				f.store.mu.Lock()
				delete(f.store.Actors, caller().Fingerprint)
				f.store.mu.Unlock()
				h.Actionable = true
			}
			return []model.LiveHold{h}, nil
		}
		start := time.Now() //nolint:forbidigo // synctest owns this clock.
		out, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, time.Minute)
		if err == nil || out.Run != nil || reads != 2 || time.Since(start) != time.Second { //nolint:forbidigo // synctest owns this clock.
			t.Fatal("rechecked hold bypassed delivery authority", out, err, reads, time.Since(start)) //nolint:forbidigo // synctest owns this clock.
		}
	})
}

func TestWaitAnyIgnoresMovingOpenBy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, db, h := observationHoldFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan waitOutcome, 1)
		go func() {
			result, err := f.s.Wait(ctx, caller(), viewQuery{ID: runID, Until: "any"}, time.Minute)
			done <- waitOutcome{result, err}
		}()
		synctest.Wait()
		wake := func(key string) {
			t.Helper()
			err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID, At: at()}, Dedupe: key}})
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		h.OpenBy = h.OpenBy.Add(time.Second)
		f.holds.setLive(runID, []model.LiveHold{h})
		wake("moving-open-by")
		select {
		case out := <-done:
			t.Fatal("moving open_by ended blocking wait", out)
		default:
		}
		h.Generation++
		f.holds.setLive(runID, []model.LiveHold{h})
		wake("new-hold-entry")
		select {
		case out := <-done:
			if out.err != nil || out.result.TimedOut || out.result.Run == nil {
				t.Fatal("new entry was not delivered", out)
			}
		default:
			t.Fatal("new hold entry was ignored")
		}
	})
}
