package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldReleaseRetryAfterHelperFailure(t *testing.T) {
	for _, pickup := range []bool{false, true} {
		t.Run(map[bool]string{false: "untouched", true: "picked-up"}[pickup], func(t *testing.T) {
			checkHoldReleaseRetry(t, pickup)
		})
	}
}

func checkHoldReleaseRetry(t *testing.T, pickup bool) {
	t.Helper()
	f := heldFixture(t)
	if pickup {
		claimCurrentHold(t, f)
	}
	failure := errors.New("helper unavailable")
	calls := 0
	f.holds.Stop = func(_ context.Context, _ stateport.Run, h model.LiveHold) error {
		calls++
		if h.PodUID != "pod-uid" || h.Generation != 1 {
			t.Fatal(h)
		}
		if calls == 1 {
			return failure
		}
		f.holds.setLive(runID, nil)
		return nil
	}
	q := apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "infra", Reason: "helper unavailable"}
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	f.restart(t)
	// An administrator may finish the same generation's release.
	call, err = f.s.PrepareRunHoldRelease(t.Context(), apicontract.Caller{Actor: admin()}, q)
	if _, err = execute(t.Context(), call, err); err != nil || calls != 2 {
		t.Fatal("release retry failed", calls, err)
	}
	list, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Holds) != 0 {
		t.Fatal("retry retained hold", page, err)
	}
}

func TestHoldReleaseDuplicateAfterSuccess(t *testing.T) {
	for _, pickup := range []bool{false, true} {
		t.Run(map[bool]string{false: "untouched", true: "picked-up"}[pickup], func(t *testing.T) {
			f := heldFixture(t)
			if pickup {
				claimCurrentHold(t, f)
			}
			calls := 0
			f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { calls++; return nil }
			q := apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "infra"}
			call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
			f.restart(t)
			call, err = f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
			_, err = execute(t.Context(), call, err)
			if calls != 1 || publicerr.Classify(err).Reason() != "hold already released" {
				t.Fatal("duplicate lost release refusal", calls, err)
			}

		})
	}
}
