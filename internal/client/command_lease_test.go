package client

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"k8s.io/utils/clock"
)

func TestCommandLeaseCleanupSurvivesCancellationAndStaysBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := testClient(t, roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Path != apicontract.CommandLeaseEndPath || req.Header.Get(apicontract.CommandLeaseHeader) != "end fixture-member" || req.Context().Err() != nil {
				t.Fatal("cleanup did not get a live end request")
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		}), nil)
		c.EndCommandLease(t.Context())
		c.commandLease = &CommandLease{member: "fixture-member"}
		c.EndCommandLease(t.Context())
		c.commandLease.attempted.Store(true)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		now := clock.RealClock{}.Now
		start := now()
		c.EndCommandLease(ctx)
		c.EndCommandLease(ctx)
		if calls != 1 || now().Sub(start) != 2*time.Second {
			t.Fatalf("cleanup made %d attempts in %v", calls, now().Sub(start))
		}
	})
}

func TestCommandLeaseCleanupKeepsLiveDeadline(t *testing.T) {
	for name, canceled := range map[string]bool{"live": false, "canceled": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				c := testClient(t, roundTrip(func(req *http.Request) (*http.Response, error) {
					calls++
					<-req.Context().Done()
					return nil, req.Context().Err()
				}), nil)
				c.commandLease = &CommandLease{}
				c.commandLease.attempted.Store(true)
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if canceled {
					cancel()
				}
				now := clock.RealClock{}.Now
				start := now()
				c.EndCommandLease(ctx)
				if calls != 1 || now().Sub(start) != time.Second {
					t.Fatal("cleanup extended the live caller deadline")
				}
				c.commandLease.attempted.Store(true)
				c.EndCommandLease(ctx)
				if calls != 1 || now().Sub(start) != time.Second {
					t.Fatal("cleanup restarted after its caller deadline")
				}
			})
		})
	}
}
