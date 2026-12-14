package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestParallelSiblingWaitClockPolicy(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"pending", "pending without Pod", "terminating", "terminating held", "terminating finished"} {
		for _, defaultOffer := range []bool{true, false} {
			name := state + "/explicit"
			if defaultOffer {
				name = state + "/default"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				checkParallelSiblingClock(t, state, defaultOffer)
			})
		}
	}
}

func checkParallelSiblingClock(t *testing.T, state string, defaultOffer bool) {
	t.Helper()
	f := liveResume(t)
	sibling := parallelSiblingState(t, f, state)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Origin.AssistDefault = defaultOffer
	owner.SeedRun(r)
	transport, advance := argojob.ClockedHoldTransport(t, f.request.Hold.PodUID)
	other := actionableTransport(f, 1)
	siblingReads := 0
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod != f.request.Hold.PodName {
			siblingReads++
			return other(ctx, q)
		}
		return transport(ctx, q)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	observations := 0
	terminalReceipts := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID != f.request.Hold.NodeID {
			checkParallelSiblingReceipt(t, h, state, string(sibling.UID))
			terminalReceipts++
			return nil
		}
		observations++
		want := int64(180000)
		checkParallelClockResult(t, h, want)
		if observations == 1 {
			advance(6 * time.Second)
		} else {
			cancel()
		}
		return nil
	}
	err = argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || observations != 2 || f.dispatches != 0 || f.writes != 0 || siblingReads != 0 {
		t.Fatal("observer queried a non-live sibling or dispatched work", err, observations, f.dispatches, f.writes, siblingReads)
	}
	if state == "terminating finished" && terminalReceipts == 0 {
		t.Fatal("terminal API Pod did not produce a sibling receipt")
	}
}

func checkParallelSiblingReceipt(t *testing.T, h model.LiveHold, state, uid string) {
	t.Helper()
	if state != "terminating finished" || h.NodeID != "other" || h.PodUID != uid || h.State != "unknown" {
		t.Error("non-live sibling receipt did not match the terminal API Pod", h)
	}
}

func checkParallelClockResult(t *testing.T, h model.LiveHold, want int64) {
	t.Helper()
	if !h.Actionable || !h.TTLPaused || h.RemainingMS != want || h.Reason != "" {
		t.Error("sibling wait changed resume readiness or the selected TTL policy", h, want)
	}
}
