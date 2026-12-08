package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldReleaseFinishesBeforeAcknowledgement(t *testing.T) {
	f := heldFixture(t)
	f.holds.Stop = func(ctx context.Context, r stateport.Run, h model.LiveHold) error {
		f.holds.setLive(runID, nil)
		phase := stepmodel.NativeFailed
		return f.s.Finished(ctx, service.FinishedRun{RunID: r.ID, Status: stepmodel.RunFailed, NativePhase: &phase})
	}
	call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "infra"})
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatalf("successful helper release reported failure after run finished: %v", err)
	}
}

func TestHoldReleaseDuplicateAfterHoldDisappears(t *testing.T) {
	f := heldFixture(t)
	calls := 0
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		calls++
		f.holds.setLive(runID, nil)
		return nil
	}
	q := apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "infra"}
	call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	call, err = f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), call, err)
	if calls != 1 || publicerr.Classify(err).Reason() != "hold already released" {
		t.Fatalf("duplicate lost release acknowledgement: calls=%d reason=%q", calls, publicerr.Classify(err).Reason())
	}
}

func TestHoldReleaseRetryRequiresCurrentAuthorization(t *testing.T) {
	for _, change := range []string{"revoked", "scope", "default hold"} {
		t.Run(change, func(t *testing.T) {
			f := heldFixture(t)
			calls := 0
			failure := errors.New("helper unavailable")
			f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { calls++; return failure }
			q := apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "infra"}
			call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), q)
			if _, err = execute(t.Context(), call, err); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			if err := changePickupAuthority(t.Context(), f, workerCaller().Actor, change); err != nil {
				t.Fatal(err)
			}
			call, err = f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), q)
			_, err = execute(t.Context(), call, err)
			if err == nil || calls != 1 {
				t.Fatalf("unauthorized retry dispatched: calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestHoldReleaseHistoryDoesNotSuppressLiveHold(t *testing.T) {
	for _, field := range []string{"pod", "generation"} {
		t.Run(field, func(t *testing.T) {
			f := heldFixture(t)
			calls := 0
			f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { calls++; return nil }
			q := apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "infra"}
			call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), q)
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
			h := fixtureHold(runID)
			if field == "pod" {
				h.PodUID += "-new"
			} else {
				h.Generation++
			}
			f.holds.setLive(runID, []model.LiveHold{h})
			call, err = f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), q)
			if _, err = execute(t.Context(), call, err); err != nil || calls != 2 {
				t.Fatal("history suppressed distinct live hold", calls, err)
			}
		})
	}
}

func TestHoldReleaseAcknowledgementErrorIsReturned(t *testing.T) {
	f := heldFixture(t)
	failure := errors.New("acknowledgement write failed")
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		f.store.WriteError = failure
		return nil
	}
	call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{ID: runID, Step: "build", Category: "infra"})
	if _, err = execute(t.Context(), call, err); !errors.Is(err, failure) {
		t.Fatal("acknowledgement error was discarded", err)
	}
}
