package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
)

// Keep the real-clock five-percent p95 comparison outside the test gate.
// This measures the ten-millisecond authentication fixture under host load;
// it is a wall-time proxy for callback overhead, not isolated CPU accounting.
func BenchmarkSourceObservationHandlerLatency(b *testing.B) {
	servers, c := sourceObservationLatencyServers(b)
	var samples [2][]time.Duration
	for i := range 100 * b.N {
		for offset := range 2 {
			arm := (i + offset) % 2
			r := httptest.NewRequest(http.MethodPost, sourcedelivery.LoadPath, strings.NewReader(`{"locator":"run","descriptor":{"version":1,"kind":"main"}}`))
			r.Header.Set("Authorization", "Bearer fixture")
			w := httptest.NewRecorder()
			start := (clock.RealClock{}).Now()
			servers[arm].ServeHTTP(w, r)
			samples[arm] = append(samples[arm], (clock.RealClock{}).Since(start))
			if w.Code != http.StatusForbidden {
				b.Fatal("unexpected response", w.Code)
			}
		}
	}
	for arm := range 2 {
		slices.Sort(samples[arm])
	}
	base, observed := samples[0][(len(samples[0])*95+99)/100-1], samples[1][(len(samples[1])*95+99)/100-1]
	b.ReportMetric(float64(base), "disabled-p95-ns")
	b.ReportMetric(float64(observed), "enabled-p95-ns")
	b.ReportMetric(100*(float64(observed)/float64(base)-1), "p95-overhead-percent")
	if observed > base*105/100 {
		b.Fatal("summary callback exceeded five-percent p95 overhead")
	}
	if c.health.source.outcomes[0][2].Load() != uint64(100*b.N) || c.health.cacheNoticeDrops.Load() != uint64(100*b.N) {
		b.Fatal("latency cohort lost outcomes")
	}
}
