package sourceplugin

import (
	"context"
	"errors"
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

// slowAuth is one source delivery server whose first authorization call
// stalls until its request context ends, holding the only auth permit.
type slowAuth struct {
	server                *sourcedelivery.Server
	permits               *sourcedelivery.Permits
	entered               chan struct{}
	calls, failures, busy atomic.Int32
}

func newSlowAuth(phase string) *slowAuth {
	a := &slowAuth{permits: &sourcedelivery.Permits{}, entered: make(chan struct{})}
	caller := sourcedelivery.Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}
	stall := func(ctx context.Context, at string) error {
		if at != phase || a.calls.Add(1) != 1 {
			return nil
		}
		close(a.entered)
		<-ctx.Done()
		return ctx.Err()
	}
	a.server = sourcedelivery.New(sourcedelivery.Config{
		Now: (clock.RealClock{}).Now, Permits: a.permits,
		Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 1, Transfers: 1, Auth: 1, WorkflowWaiters: 1},
		Authenticate: func(ctx context.Context, _ string) (sourcedelivery.Caller, error) {
			return caller, stall(ctx, "authenticate")
		},
		Run: func(ctx context.Context, _ string) (sourcedelivery.Run, error) {
			if err := stall(ctx, "lookup"); err != nil {
				return sourcedelivery.Run{}, err
			}
			return stagedRun(caller), nil
		},
		Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			return sourcedelivery.Staged{Body: io.NopCloser(strings.NewReader("source")), Bytes: 6}, nil
		},
		RecordFailure: func(context.Context, sourcedelivery.Caller, time.Time) error { a.failures.Add(1); return nil },
		Metric: func(summary sourcedelivery.Summary) {
			if summary.Reason == "auth-cap" {
				a.busy.Add(1)
			}
		},
	})
	return a
}

func stagedRun(caller sourcedelivery.Caller) sourcedelivery.Run {
	run := sourcedelivery.Run{Namespace: caller.Namespace, Workflow: caller.Workflow, UID: caller.UID}
	run.Admission.RunID = "run"
	run.Admission.Digest = strings.Repeat("a", 64)
	run.Admission.SourceBindings = []sourcecontract.Binding{{Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}}}
	return run
}

// hold sends the stalling request and returns its eventual reply.
func (a *slowAuth) hold(t *testing.T) <-chan *http.Response {
	t.Helper()
	holder := make(chan *http.Response, 1)
	go func() {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://source.invalid"+sourcedelivery.LoadPath,
			strings.NewReader(`{"locator":"run","descriptor":{"version":1,"kind":"main"}}`))
		if err != nil {
			t.Error(err)
			return
		}
		r.Header.Set("Authorization", "Bearer bound-token")
		w := httptest.NewRecorder()
		a.server.ServeHTTP(w, r)
		holder <- w.Result()
	}()
	<-a.entered
	if a.permits.Active[sourcedelivery.Auth].Load() != 1 {
		t.Fatal("slow authorization did not occupy the pool")
	}
	return holder
}

func (a *slowAuth) client(t *testing.T) *Client {
	return &Client{endpoint: "https://source.invalid" + sourcedelivery.LoadPath, tokenFile: identity(t),
		now: (clock.RealClock{}).Now, wait: wait, jitter: func(time.Duration) time.Duration { return 0 },
		http: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			a.server.ServeHTTP(w, r)
			return w.Result(), nil
		})}}
}

func checkSlowAuthorizationLoad(t *testing.T, phase string, budget time.Duration) {
	t.Helper()
	a := newSlowAuth(phase)
	holder := a.hold(t)
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	path := filepath.Join(t.TempDir(), "source.tgz")
	input := &artifact.Artifact{Plugin: &artifact.PluginArtifact{Name: "oberth", Key: "run", Configuration: `{"version":1,"kind":"main"}`}}
	started := (clock.RealClock{}).Now()
	err := a.client(t).Load(ctx, input, path)
	res := loadResult{err: err, elapsed: (clock.RealClock{}).Since(started), path: path}
	if budget < 10*time.Second {
		checkExpiredLoad(t, ctx.Err(), budget, res)
	} else {
		checkRecoveredLoad(t, res)
	}
	a.checkReleased(t, <-holder)
}

type loadResult struct {
	err     error
	elapsed time.Duration
	path    string
}

func checkExpiredLoad(t *testing.T, ctxErr error, budget time.Duration, res loadResult) {
	t.Helper()
	if res.err == nil || res.elapsed != budget || !errors.Is(ctxErr, context.DeadlineExceeded) {
		t.Fatalf("capacity wait escaped the step deadline: err=%v elapsed=%s", res.err, res.elapsed)
	}
	if _, err := os.Stat(res.path); !os.IsNotExist(err) {
		t.Fatal("expired load published source", err)
	}
}

func checkRecoveredLoad(t *testing.T, res loadResult) {
	t.Helper()
	body, readErr := os.ReadFile(res.path)
	if res.err != nil || readErr != nil || string(body) != "source" || res.elapsed < 10*time.Second || res.elapsed > 11*time.Second {
		t.Fatalf("capacity did not recover: err=%v read=%v body=%q elapsed=%s", res.err, readErr, body, res.elapsed)
	}
}

func (a *slowAuth) checkReleased(t *testing.T, reply *http.Response) {
	t.Helper()
	defer reply.Body.Close()
	if reply.StatusCode != 503 || reply.Header.Get("Retry-After") != "10" || a.failures.Load() != 0 {
		t.Fatalf("phase expiry became terminal: status=%d headers=%v failures=%d", reply.StatusCode, reply.Header, a.failures.Load())
	}
	auth := sourcedelivery.Auth
	if a.busy.Load() == 0 || a.permits.Active[auth].Load() != 0 || a.permits.Peak[auth].Load() != 1 {
		t.Fatalf("capacity was bypassed or leaked: busy=%d active=%d peak=%d", a.busy.Load(), a.permits.Active[auth].Load(), a.permits.Peak[auth].Load())
	}
}
