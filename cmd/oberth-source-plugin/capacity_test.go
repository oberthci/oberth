package main

import (
	"context"
	"crypto/tls"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	artifact "github.com/argoproj/argo-workflows/v4/pkg/apiclient/artifact"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/sourceplugin"
	"k8s.io/utils/clock"
)

func TestAuthorizationCapacityAcceptsNRefusesNPlusOne(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	server := sourcedelivery.New(sourcedelivery.Config{Now: instant, Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 2, WorkflowWaiters: 16},
		Authenticate: func(context.Context, string) (sourcedelivery.Caller, error) {
			entered <- struct{}{}
			<-release
			return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: "unauthenticated"}
		},
		Run: func(context.Context, string) (sourcedelivery.Run, error) {
			t.Error("unverified identity reached run read")
			return sourcedelivery.Run{}, nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			t.Error("busy auth reached export")
			return sourcedelivery.Staged{}, nil
		}})
	request := sourcedelivery.LoadRequest{Locator: "run", Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = load(t, server, request, "Bearer valid") }()
	}
	<-entered
	<-entered
	finishCapacityProbe(t, capacityProbe{server: server, request: request, entered: entered, release: release, workers: &wg})
}
func TestWorkflowAuthorizationCapacityAcceptsTwoRefusesThird(t *testing.T) {
	f := gittest.New(t)
	b := f.Binding()
	p := prepared(t, b)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	server := sourcedelivery.New(sourcedelivery.Config{Now: instant, Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 10, WorkflowWaiters: 16},
		Authenticate: func(context.Context, string) (sourcedelivery.Caller, error) {
			return sourcedelivery.Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Run: func(context.Context, string) (sourcedelivery.Run, error) {
			entered <- struct{}{}
			<-release
			return sourcedelivery.Run{Admission: p.View(), Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			return sourcedelivery.Staged{}, &sourcedelivery.Failure{Code: "unavailable", Reason: "export-slot"}
		}})
	request := sourcedelivery.LoadRequest{Locator: "run-1", Descriptor: b.Descriptor}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = load(t, server, request, "Bearer valid") }()
	}
	<-entered
	<-entered
	finishCapacityProbe(t, capacityProbe{server: server, request: request, entered: entered, release: release, workers: &wg})
}

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (brokenBody) Close() error             { return nil }
func TestPostStreamFailureWithholdsReceiptAndCountsFixedMetric(t *testing.T) {
	f := gittest.New(t)
	b := f.Binding()
	p := prepared(t, b)
	var metrics []string
	server := sourcedelivery.New(sourcedelivery.Config{Now: instant, Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 10, WorkflowWaiters: 16}, Metric: func(summary sourcedelivery.Summary) { metrics = append(metrics, summary.Code+"/"+summary.Reason) },
		Authenticate: func(context.Context, string) (sourcedelivery.Caller, error) {
			return sourcedelivery.Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Run: func(context.Context, string) (sourcedelivery.Run, error) {
			return sourcedelivery.Run{Admission: p.View(), Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			return sourcedelivery.Staged{Body: brokenBody{}}, nil
		}})
	w := load(t, server, sourcedelivery.LoadRequest{Locator: "run-1", Descriptor: b.Descriptor}, "Bearer valid")
	if w.Result().Trailer.Get(sourcedelivery.ReceiptTrailer) != "" || len(metrics) != 1 || metrics[0] != "unavailable/other" {
		t.Fatalf("%v %v", w.Header(), metrics)
	}
}
func TestWireReceiptValidatesEveryRequiredField(t *testing.T) {
	request := sourcedelivery.LoadRequest{Locator: "run", Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}}
	count := int64(0)
	index := 0
	digest := strings.Repeat("a", 64)
	good := sourcedelivery.LoadReceipt{Version: 1, Locator: request.Locator, Descriptor: request.Descriptor, Stream: sourcedelivery.StreamReceipt{AdmissionDigest: digest, Digest: digest, Bytes: &count, Payload: sourcedelivery.Payload{Kind: sourcecontract.Main, Index: &index}}}
	for _, change := range []func(*sourcedelivery.LoadReceipt){func(r *sourcedelivery.LoadReceipt) { r.Version = 2 }, func(r *sourcedelivery.LoadReceipt) { r.Locator = "another" }, func(r *sourcedelivery.LoadReceipt) { r.Stream.AdmissionDigest = "" }, func(r *sourcedelivery.LoadReceipt) { r.Stream.Bytes = nil }, func(r *sourcedelivery.LoadReceipt) { r.Stream.Payload.Index = nil }, func(r *sourcedelivery.LoadReceipt) { r.Stream.Payload.Kind = sourcecontract.Pinned }} {
		changed := good
		change(&changed)
		value, err := sourcedelivery.EncodeReceipt(changed)
		if err != nil {
			t.Fatal(err)
		}
		if sourcedelivery.VerifyReceipt(value, request, digest) == nil {
			t.Fatal("accepted mutated receipt")
		}
	}
	value, err := sourcedelivery.EncodeReceipt(good)
	if err != nil || sourcedelivery.VerifyReceipt(value, request, digest) != nil {
		t.Fatal(err)
	}
}

func TestActiveTransferCapacityAcceptsTwoWaitsForThird(t *testing.T) {
	f := gittest.New(t)
	b := f.Binding()
	p := prepared(t, b)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	server := sourcedelivery.New(sourcedelivery.Config{Now: instant, Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 10, WorkflowWaiters: 16},
		Authenticate: func(context.Context, string) (sourcedelivery.Caller, error) {
			return sourcedelivery.Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Run: func(context.Context, string) (sourcedelivery.Run, error) {
			return sourcedelivery.Run{Admission: p.View(), Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			entered <- struct{}{}
			<-release
			return sourcedelivery.Staged{Body: io.NopCloser(strings.NewReader("source")), Bytes: 6}, nil
		}})
	request := sourcedelivery.LoadRequest{Locator: "run-1", Descriptor: b.Descriptor}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = load(t, server, request, "Bearer valid") }()
	}
	<-entered
	<-entered
	finishWaitingTransfer(t, capacityProbe{server: server, request: request, entered: entered, release: release, workers: &wg})
}

func finishWaitingTransfer(t *testing.T, p capacityProbe) {
	t.Helper()
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- load(t, p.server, p.request, "Bearer valid") }()
	select {
	case w := <-response:
		t.Errorf("transfer returned before capacity was released: %d", w.Code)
	case <-p.entered:
		t.Error("third transfer exceeded the two active slots")
	case <-time.After(20 * time.Millisecond):
	}
	close(p.release)
	p.workers.Wait()
	select {
	case w := <-response:
		if w.Code != 200 {
			t.Errorf("waiting transfer status %d", w.Code)
		}
	case <-time.After(time.Second):
		t.Error("waiting transfer did not finish after capacity was released")
	}
}

type capacityProbe struct {
	server           *sourcedelivery.Server
	request          sourcedelivery.LoadRequest
	entered, release chan struct{}
	workers          *sync.WaitGroup
}

func finishCapacityProbe(t *testing.T, p capacityProbe) {
	t.Helper()
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- load(t, p.server, p.request, "Bearer valid") }()
	admitted := false
	select {
	case w := <-response:
		if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
			t.Errorf("busy status %d: %v", w.Code, w.Header())
		}
	case <-p.entered:
		admitted = true
		t.Error("N+1 request entered a capacity-limited phase")
	}
	close(p.release)
	p.workers.Wait()
	if admitted {
		<-response
	}
}

func TestLoadRetriesSaturatedAuthorizationUntilPoolReleased(t *testing.T) {
	f := gittest.New(t)
	cache := f.Cache(t, nil)
	binding := f.Binding()
	p := prepared(t, binding)
	entered, release := make(chan struct{}), make(chan struct{})
	var failures, authentications atomic.Int32
	permits := &sourcedelivery.Permits{}
	outcomes := make(chan string, 3)
	server := sourcedelivery.New(sourcedelivery.Config{Now: clock.RealClock{}.Now, Permits: permits,
		Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 1, WorkflowWaiters: 16},
		Metric:  func(summary sourcedelivery.Summary) { outcomes <- summary.Code },
		Authenticate: func(context.Context, string) (sourcedelivery.Caller, error) {
			if authentications.Add(1) == 1 {
				close(entered)
				<-release
			}
			return sourcedelivery.Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Run: func(context.Context, string) (sourcedelivery.Run, error) {
			return sourcedelivery.Run{Admission: p.View(), Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		}, Stage: cache.Stage,
		RecordFailure: func(context.Context, sourcedelivery.Caller, time.Time) error { failures.Add(1); return nil },
	})
	occupied := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		occupied <- load(t, server, sourcedelivery.LoadRequest{Locator: "run-1", Descriptor: binding.Descriptor}, "Bearer valid")
	}()
	<-entered
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	cert, ca := testCertificate(t)
	https := httptest.NewUnstartedServer(server)
	https.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	https.StartTLS()
	defer https.Close()
	cfg := sourceplugin.Config{Endpoint: https.URL, ServerName: "source.test", CAPEM: ca, TokenFile: pluginIdentity(t), Now: clock.RealClock{}.Now}
	retry := &authorizationRetry{permits: permits, failures: &failures, release: unblock, occupied: occupied}
	cfg.Jitter = func(delay time.Duration) time.Duration { return delay }
	cfg.Wait = func(ctx context.Context, delay time.Duration) error { return retry.wait(t, ctx, delay) }
	client, err := sourceplugin.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	path := filepath.Join(t.TempDir(), "source.tgz")
	input := &artifact.Artifact{Plugin: &artifact.PluginArtifact{Name: "oberth", Key: "run-1", Configuration: `{"version":1,"kind":"main"}`}}
	if err := client.Load(ctx, input, path); err != nil {
		t.Fatal(err)
	}
	checkSourceArchive(t, path)
	first, second, third := <-outcomes, <-outcomes, <-outcomes
	if retry.waits != 1 || first != "unavailable" || second != "ok" || third != "ok" || failures.Load() != 0 || permits.Active[sourcedelivery.Auth].Load() != 0 {
		t.Fatalf("Load did not recover from capacity: outcomes=%v waits=%d failures=%d active=%d", []string{first, second, third}, retry.waits, failures.Load(), permits.Active[sourcedelivery.Auth].Load())
	}
}

type authorizationRetry struct {
	permits  *sourcedelivery.Permits
	failures *atomic.Int32
	release  func()
	occupied <-chan *httptest.ResponseRecorder
	waits    int
}

func (r *authorizationRetry) wait(t *testing.T, ctx context.Context, delay time.Duration) error {
	t.Helper()
	r.waits++
	if r.waits != 1 || delay != 2*time.Second || r.permits.Active[sourcedelivery.Auth].Load() != 1 || r.failures.Load() != 0 {
		t.Errorf("unexpected authorization retry: waits=%d delay=%s active=%d failures=%d", r.waits, delay, r.permits.Active[sourcedelivery.Auth].Load(), r.failures.Load())
	}
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		t.Errorf("retry lost the step deadline: %v", ctx.Err())
	}
	r.release()
	if reply := <-r.occupied; reply.Code != 200 {
		t.Errorf("occupied load failed: %d", reply.Code)
	}
	return nil
}
