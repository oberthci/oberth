package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"testing"
	"testing/synctest"
)

func TestObserverReadSharingEventRecheck(t *testing.T) {
	for _, change := range []string{"revoke", "hide-repository"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := sharingFixture(t)
				for range 2 {
					h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
				}
				synctest.Wait()
				changeDeliveryAuthority(t, h.serviceFixture, t.Context(), change)
				close(h.release)
				synctest.Wait()
				for range 2 {
					if r := <-h.results; r.err == nil || len(r.page.Events) != 0 {
						t.Fatal("changed authority received an event snapshot", r)
					}
				}
				if n := h.reads.Load(); n != 1 {
					t.Fatal("event flight reread after authority changed", n)
				}
			})
		})
	}
}
