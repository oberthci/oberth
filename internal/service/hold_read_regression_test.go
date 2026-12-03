package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldReadWithoutControlPermissionSkipsPickup(t *testing.T) {
	for _, kind := range []string{"list", "log"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := pickupReadFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Origin.AssistDefault, r.Origin.Actor = true, "another-pusher"
			f.store.native.SeedRun(r)
			for range 3 {
				if err := readPickup(t, f, kind); err != nil {
					t.Fatal("control permission blocked the read", err)
				}
			}
			if f.store.Calls()["Assist"] != 0 {
				t.Fatal("reader recorded assistance", f.store.Calls())
			}
			select {
			case err := <-f.errors:
				t.Fatal("optional pickup logged a permission refusal", err)
			default:
			}
			// An explicit control action still returns the ownership refusal.
			err = controlDefaultHold(t, f, caller(), "exec")
			requireCode(t, err, publicerr.Forbidden)
		})
	}
}
