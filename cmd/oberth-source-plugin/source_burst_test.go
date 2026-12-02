package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	artifact "github.com/argoproj/argo-workflows/v4/pkg/apiclient/artifact"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/sourceplugin"
	"k8s.io/utils/clock"
)

func TestColdSourceBurstUsesRealDelivery(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Real source delivery requires Linux process ownership.")
	}
	b, err := sourcedelivery.ResolveSettings(&runtimeconfig.Capacity{ConcurrentRuns: 30})
	storeOK(t, err)
	runColdSourceBurst(t, b, 3, 2)
}

func TestSourceDeliveryBurstMeasurements(t *testing.T) {
	if os.Getenv("OBERTH_SOURCE_BURST") != "1" {
		t.Skip("Set OBERTH_SOURCE_BURST=1 for 30/100 cold source measurements.")
	}
	repositories := 8
	if raw := os.Getenv("OBERTH_SOURCE_BURST_REPOSITORIES"); raw != "" {
		var err error
		repositories, err = strconv.Atoi(raw)
		if err != nil || repositories < 1 || repositories > 8 {
			t.Fatal("OBERTH_SOURCE_BURST_REPOSITORIES must be 1 to 8")
		}
	}
	for _, runs := range []int{30, 100} {
		for _, profile := range []string{"old", "sized"} {
			t.Run(fmt.Sprintf("%s-%d", profile, runs), func(t *testing.T) {
				if runtime.GOOS != "linux" {
					t.Skip("Real source delivery requires Linux process ownership.")
				}
				budgets := sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 32, WorkflowWaiters: 16}
				if profile == "sized" {
					var err error
					budgets, err = sourcedelivery.ResolveSettings(&runtimeconfig.Capacity{ConcurrentRuns: runs})
					storeOK(t, err)
				}
				runColdSourceBurst(t, budgets, runs, repositories)
			})
		}
	}
}

func runColdSourceBurst(t *testing.T, budgets sourcedelivery.Budgets, runs, repositories int) {
	t.Helper()
	f := newSourceBurstFixture(t, budgets)
	f.seed(t, runs, repositories)
	auth := f.authentication()
	var delivered atomic.Int64
	// The production permit counters also prove each cold request owns a build.
	handler := sourcedelivery.New(sourcedelivery.Config{Now: clock.RealClock{}.Now, Budgets: &budgets, Permits: &f.permits, Authenticate: auth.Authenticate, Run: func(ctx context.Context, id string) (sourcedelivery.Run, error) {
		return storedSource(ctx, f.state, id)
	}, Stage: f.cache.Stage, Metric: func(s sourcedelivery.Summary) {
		if s.Code == "ok" {
			delivered.Add(1)
		}
	}})
	cert, ca := testCertificate(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(&burstNetwork{ResponseWriter: w, ctx: r.Context()}, r)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()
	cfg := sourceplugin.Config{Endpoint: server.URL, ServerName: "source.test", CAPEM: ca, Now: clock.RealClock{}.Now}
	latencies := make([]time.Duration, runs)
	start := make(chan struct{})
	var workers sync.WaitGroup
	started := (clock.RealClock{}).Now()
	for i := range runs {
		workers.Go(func() {
			<-start
			latencies[i] = burstLoad(t, cfg, i)
		})
	}
	close(start)
	workers.Wait()
	total := (clock.RealClock{}).Now().Sub(started)
	if delivered.Load() != int64(runs) || f.builds.Load() != int64(runs) {
		t.Fatal("burst did not deliver every binding", delivered.Load(), f.builds.Load(), runs)
	}
	for phase, limit := range map[sourcedelivery.Phase]int{sourcedelivery.Export: budgets.Exports, sourcedelivery.Archive: budgets.Archives, sourcedelivery.Transfer: budgets.Transfers, sourcedelivery.Auth: budgets.Auth} {
		if peak := f.permits.Peak[phase].Load(); peak < 1 || peak > int64(limit) {
			t.Error("burst exceeded permit", phase, peak, limit)
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	t.Logf("runs=%d repositories=%d E/A/T/H/W=%d/%d/%d/%d/%d ttfb_min=%s ttfb_p50=%s ttfb_p95=%s ttfb_max=%s burst=%s", runs, repositories, budgets.Exports, budgets.Archives, budgets.Transfers, budgets.Auth, budgets.WorkflowWaiters, latencies[0], latencies[(runs-1)/2], latencies[(95*runs+99)/100-1], latencies[runs-1], total)
}

func burstLoad(t *testing.T, cfg sourceplugin.Config, i int) time.Duration {
	t.Helper()
	dir := t.TempDir()
	id := fmt.Sprintf("burst-%d", i)
	cfg.TokenFile = filepath.Join(dir, "token")
	storeOK(t, os.WriteFile(cfg.TokenFile, []byte(id), 0600))
	client, err := sourceplugin.New(cfg)
	storeOK(t, err)
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	started := cfg.Now()
	var first atomic.Int64
	// Retried capacity responses precede the final successful response; retain
	// the final TTFB, including all client capacity waits in the elapsed time.
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { first.Store(int64(cfg.Now().Sub(started))) }})
	path := filepath.Join(dir, "source.tgz")
	storeOK(t, client.Load(ctx, &artifact.Artifact{Plugin: &artifact.PluginArtifact{Name: "oberth", Key: id, Configuration: `{"version":1,"kind":"main"}`}}, path))
	checkSourceArchive(t, path)
	return time.Duration(first.Load())
}

// Emulate a 16 MiB/s consumer only at the network edge. The body, compression,
// capacity waits, cancellation, receipt and client retry path are unchanged.
// Each gzip archive carries ~2 MiB (1 MiB tree plus detached Git history).
// Unwrap preserves the production write deadlines.
type burstNetwork struct {
	http.ResponseWriter
	ctx context.Context
}

func (w *burstNetwork) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *burstNetwork) Write(p []byte) (int, error) {
	timer := time.NewTimer(time.Duration(len(p)) * time.Second / (16 << 20))
	defer timer.Stop()
	select {
	case <-w.ctx.Done():
		return 0, context.Cause(w.ctx)
	case <-timer.C:
		return w.ResponseWriter.Write(p)
	}
}
