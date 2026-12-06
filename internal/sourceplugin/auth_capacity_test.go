package sourceplugin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	artifact "github.com/argoproj/argo-workflows/v4/pkg/apiclient/artifact"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
)

func TestLoadWaitsForSlowAuthorizationWithinStepDeadline(t *testing.T) {
	for _, phase := range []string{"authenticate", "lookup"} {
		for _, budget := range []time.Duration{5 * time.Second, 30 * time.Second} {
			t.Run(phase+"/"+budget.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkSlowAuthorizationLoad(t, phase, budget) })
			})
		}
	}
}

func checkSlowAuthorizationLoad(t *testing.T, phase string, budget time.Duration) {
	t.Helper()
	descriptor := sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}
	caller := sourcedelivery.Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}
	entered := make(chan struct{})
	var calls, failures, busy atomic.Int32
	permits := &sourcedelivery.Permits{}
	stallFirst := func(ctx context.Context) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	server := sourcedelivery.New(sourcedelivery.Config{
		Now: (clock.RealClock{}).Now, Permits: permits,
		Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 1, Transfers: 1, Auth: 1, WorkflowWaiters: 1},
		Authenticate: func(ctx context.Context, _ string) (sourcedelivery.Caller, error) {
			if phase == "authenticate" {
				return caller, stallFirst(ctx)
			}
			return caller, nil
		},
		Run: func(ctx context.Context, _ string) (sourcedelivery.Run, error) {
			if phase == "lookup" {
				if err := stallFirst(ctx); err != nil {
					return sourcedelivery.Run{}, err
				}
			}
			run := sourcedelivery.Run{Namespace: caller.Namespace, Workflow: caller.Workflow, UID: caller.UID}
			run.Admission.RunID = "run"
			run.Admission.Digest = strings.Repeat("a", 64)
			run.Admission.SourceBindings = []sourcecontract.Binding{{Descriptor: descriptor}}
			return run, nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			return sourcedelivery.Staged{Body: io.NopCloser(strings.NewReader("source")), Bytes: 6}, nil
		},
		RecordFailure: func(context.Context, sourcedelivery.Caller, time.Time) error { failures.Add(1); return nil },
		Metric: func(summary sourcedelivery.Summary) {
			if summary.Reason == "auth-cap" {
				busy.Add(1)
			}
		},
	})
	client := &Client{endpoint: "https://source.invalid" + sourcedelivery.LoadPath, tokenFile: identity(t),
		now: (clock.RealClock{}).Now, wait: wait, jitter: func(time.Duration) time.Duration { return 0 },
		http: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			server.ServeHTTP(w, r)
			return w.Result(), nil
		})}}
	holder := make(chan *http.Response, 1)
	go func() {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, client.endpoint,
			strings.NewReader(`{"locator":"run","descriptor":{"version":1,"kind":"main"}}`))
		if err != nil {
			t.Error(err)
			return
		}
		r.Header.Set("Authorization", "Bearer bound-token")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		holder <- w.Result()
	}()
	<-entered
	if permits.Active[sourcedelivery.Auth].Load() != 1 {
		t.Fatal("slow authorization did not occupy the pool")
	}
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	path := filepath.Join(t.TempDir(), "source.tgz")
	input := &artifact.Artifact{Plugin: &artifact.PluginArtifact{Name: "oberth", Key: "run", Configuration: `{"version":1,"kind":"main"}`}}
	started := (clock.RealClock{}).Now()
	err := client.Load(ctx, input, path)
	elapsed := (clock.RealClock{}).Since(started)
	if budget < 10*time.Second {
		if err == nil || elapsed != budget || ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("capacity wait escaped the step deadline: err=%v elapsed=%s", err, elapsed)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("expired load published source", err)
		}
	} else {
		body, readErr := os.ReadFile(path)
		if err != nil || readErr != nil || string(body) != "source" || elapsed < 10*time.Second || elapsed > 11*time.Second {
			t.Fatalf("capacity did not recover: err=%v read=%v body=%q elapsed=%s", err, readErr, body, elapsed)
		}
	}
	reply := <-holder
	defer reply.Body.Close()
	if reply.StatusCode != 503 || reply.Header.Get("Retry-After") != "10" || failures.Load() != 0 {
		t.Fatalf("phase expiry became terminal: status=%d headers=%v failures=%d", reply.StatusCode, reply.Header, failures.Load())
	}
	if busy.Load() == 0 || permits.Active[sourcedelivery.Auth].Load() != 0 || permits.Peak[sourcedelivery.Auth].Load() != 1 {
		t.Fatalf("capacity was bypassed or leaked: busy=%d active=%d peak=%d", busy.Load(), permits.Active[sourcedelivery.Auth].Load(), permits.Peak[sourcedelivery.Auth].Load())
	}
}
