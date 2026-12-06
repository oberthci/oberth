package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
)

// A stalled log consumer must add no wait to the HTTP handler. Virtual time
// measures blocking independently of host load; CPU cost belongs in benchmarks.
func TestSourceObservationHandlerLatency(t *testing.T) {
	synctest.Test(t, checkSourceObservationHandlerWait)
}

func checkSourceObservationHandlerWait(t *testing.T) {
	t.Helper()
	servers, c := sourceObservationLatencyServers(t)
	for i := range 100 {
		for offset := range 2 {
			arm := (i + offset) % 2
			r := httptest.NewRequest(http.MethodPost, sourcedelivery.LoadPath, strings.NewReader(`{"locator":"run","descriptor":{"version":1,"kind":"main"}}`))
			r.Header.Set("Authorization", "Bearer fixture")
			w := httptest.NewRecorder()
			start := (clock.RealClock{}).Now()
			servers[arm].ServeHTTP(w, r)
			if waited := (clock.RealClock{}).Since(start); waited != 10*time.Millisecond {
				t.Fatal("handler waited beyond authentication with a stalled log consumer", arm, waited)
			}
			if w.Code != http.StatusForbidden {
				t.Fatal("unexpected response", w.Code)
			}
		}
	}
	if c.health.source.outcomes[0][2].Load() != 100 || c.health.cacheNoticeDrops.Load() != 100 {
		t.Fatal("latency cohort lost outcomes")
	}
}

// Both cohorts share authentication and a full notice queue.
func sourceObservationLatencyServers(t testing.TB) ([2]*sourcedelivery.Server, *composition) {
	t.Helper()
	c := &composition{health: &health{}, cacheNotices: make(chan cacheNotice, 128)}
	o := &serverOwners{c: c}
	for range cap(c.cacheNotices) {
		c.cacheNotices <- cacheNotice{}
	}
	cfg := sourcedelivery.Config{Now: (clock.RealClock{}).Now, Authenticate: func(context.Context, string) (sourcedelivery.Caller, error) {
		(clock.RealClock{}).Sleep(10 * time.Millisecond)
		return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: "forbidden"}
	}, Run: func(context.Context, string) (sourcedelivery.Run, error) { return sourcedelivery.Run{}, nil }, Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
		t.Fatal("forbidden load staged source")
		return sourcedelivery.Staged{}, nil
	}}
	servers := [2]*sourcedelivery.Server{sourcedelivery.New(cfg), nil}
	cfg.Metric = o.sourceObservation
	servers[1] = sourcedelivery.New(cfg)
	return servers, c
}
