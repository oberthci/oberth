package service_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestTaskCommitRegistrationWake(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		ref   bool
		delay time.Duration
	}{{"sha", false, 500 * time.Millisecond}, {"branch", true, 500 * time.Millisecond}, {"late", false, 11 * time.Second}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) { checkCommitRegistrationWake(t, tc.ref, tc.delay) })
		})
	}
}

func checkCommitRegistrationWake(t *testing.T, ref bool, delay time.Duration) {
	t.Helper()
	f, db, _, _ := realNoticeFixture(t)
	start := rvNow()
	f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
	f.restart(t)
	sha := strings.Repeat("c", 40)
	args := apicontract.WaitArgs{Repo: repository, SHA: sha}
	if ref {
		args.SHA = ""
		args.Ref = "main"
		f.git.Resolve = func(_ context.Context, _ string, name string) (gitport.Ref, error) {
			return gitport.Ref{Name: name, ObjectSHA: sha, CommitSHA: sha}, nil
		}
	}
	task := createObservation(t, f, "commit_wait", args)
	who := workerCaller()
	who.CredentialID = "round3"
	srv := serviceHTTPServer(t, f, apifake.NewAuth(who))
	requests := 0
	_, exchange := latencyExchange(t, srv.Handler(), latencyTrace{func() time.Duration { return rvNow().Sub(start) }, &requests})
	changed := make(chan struct{})
	go func() {
		<-time.NewTimer(delay).C
		b := batch(t)
		b.ReceiveID = "later-receive"
		b.Runs[0].Request.ReceiveID = b.ReceiveID
		b.Runs[0].Request.ObjectSHA = sha
		b.Runs[0].Request.CommitSHA = new(sha)
		id := "12345678000000000000000000000003"
		b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
		if _, err := db.AcceptBatch(t.Context(), b); err != nil {
			t.Error(err)
		}
		if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: id, Status: stepmodel.RunPassed}); err != nil {
			t.Error(err)
		}
		close(changed)
	}()
	for task.Status == "working" {
		task = round3Reply(t, exchange(rvTaskWire("tasks/get", map[string]any{"taskId": task.TaskID})))
		if task.Status == "working" {
			<-time.NewTimer(time.Second).C
		}
	}
	<-changed
	if task.Status != "completed" || rvNow().Sub(start)-delay >= 3*time.Second {
		t.Fatal("registration wake was late", task.Status, rvNow().Sub(start)-delay)
	}
}

func round3Reply(t *testing.T, data json.RawMessage) apicontract.Task {
	t.Helper()
	var out struct {
		Result apicontract.Task
		Error  json.RawMessage
	}
	if json.Unmarshal(data, &out) != nil || len(out.Error) > 0 || out.Result.TaskID == "" {
		t.Fatalf("task reply: %s", data)
	}
	return out.Result
}

type round3SlowRuns struct{ service.RunStore }

func (r round3SlowRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	select {
	case <-time.NewTimer(500 * time.Millisecond).C:
		return r.RunStore.Run(ctx, id)
	case <-ctx.Done():
		return stateport.Run{}, ctx.Err()
	}
}

func TestTaskLateWakeLeavesReadBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, db, _, _ := realNoticeFixture(t)
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
		start := rvNow()
		f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
		f.c.Runs = round3SlowRuns{db}
		f.restart(t)
		done := make(chan struct{})
		go func() { <-time.NewTimer(9250 * time.Millisecond).C; finishTaskScope(t, f, "commit_wait"); close(done) }()
		first, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil || first.Status != "working" || rvNow().Sub(start) != 9*time.Second {
			t.Fatal("late wake entered a short evaluation", first.Status, err, rvNow().Sub(start))
		}
		<-time.NewTimer(time.Second).C
		<-done
		next, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil || next.Status != "completed" {
			t.Fatal("next get lost late change", next.Status, err)
		}
	})
}

func TestTaskBridgeDrainRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, db, path, _ := realNoticeFixture(t)
		start := rvNow()
		f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
		f.restart(t)
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
		who := workerCaller()
		who.CredentialID = "round3"
		auth := apifake.NewAuth(who)
		old := serviceHTTPServer(t, f, auth)
		var current atomic.Pointer[api.Server]
		current.Store(old)
		requests := 0
		rt, _ := latencyExchange(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { current.Load().Handler().ServeHTTP(w, r) }), latencyTrace{func() time.Duration { return rvNow().Sub(start) }, &requests})
		var down atomic.Bool
		var refused atomic.Int64
		transport := reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
			if down.Load() {
				refused.Add(1)
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
			}
			return rt.RoundTrip(r)
		})
		exchange := latencyBridge(t, transport, f.c.Now)
		go func() { <-time.NewTimer(500 * time.Millisecond).C; down.Store(true); old.BeginDrain() }()
		first := round3Reply(t, exchange(rvTaskWire("tasks/get", map[string]any{"taskId": task.TaskID})))
		if first.Status != "working" || rvNow().Sub(start) != 500*time.Millisecond {
			t.Fatal("idle get delayed drain", first.Status, rvNow().Sub(start))
		}
		resumed := make(chan struct{})
		go func() {
			<-time.NewTimer(3 * time.Second).C
			if err := f.s.Shutdown(t.Context()); err != nil {
				t.Error(err)
			}
			if err := db.Close(); err != nil {
				t.Error(err)
			}
			reopenNoticeStore(t, f, path)
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed}); err != nil {
				t.Error(err)
			}
			current.Store(serviceHTTPServer(t, f, auth))
			down.Store(false)
			close(resumed)
		}()
		nextRequest := rvTaskWire("tasks/get", map[string]any{"taskId": task.TaskID})
		nextRequest.ID = json.RawMessage(`"after-restart"`)
		next := round3Reply(t, exchange(nextRequest))
		<-resumed
		if next.Status != "completed" || refused.Load() == 0 {
			t.Fatal("bridge did not ride through refused dial", next.Status, refused.Load())
		}
		t.Logf("working at 0.5s, %d refused dials, completed at %s", refused.Load(), rvNow().Sub(start))
	})
}

type round3ScopeEvents struct {
	service.EventStore
	stateport.ObservationStore
	scopes chan stateport.ChangeScope
}

func (e round3ScopeEvents) Subscribe(scope stateport.ChangeScope) stateport.Subscription {
	if len(scope.Observations) > 0 {
		e.scopes <- scope
	}
	return e.EventStore.Subscribe(scope)
}

func TestTaskCommitRegistrationNarrowsScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, db, _, _ := realNoticeFixture(t)
		watched := round3ScopeEvents{db, db, make(chan stateport.ChangeScope, 4)}
		f.c.Events = watched
		f.restart(t)
		sha := strings.Repeat("c", 40)
		task := createObservation(t, f, "commit_wait", apicontract.WaitArgs{Repo: repository, SHA: sha})
		done := make(chan apicontract.Task, 1)
		go func() {
			out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
			if err != nil {
				t.Error(err)
			}
			done <- out
		}()
		synctest.Wait()
		scope := <-watched.scopes
		if len(scope.Repositories) != 1 || scope.Repositories[0] != repository {
			t.Fatal("unbound task did not watch repository", scope)
		}
		b := batch(t)
		b.ReceiveID = "later-receive"
		b.Runs[0].Request.ReceiveID = b.ReceiveID
		b.Runs[0].Request.ObjectSHA = sha
		b.Runs[0].Request.CommitSHA = new(sha)
		id := "12345678000000000000000000000003"
		b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
		if _, err := db.AcceptBatch(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case scope = <-watched.scopes:
		default:
			t.Fatal("bound task did not narrow its scope")
		}
		if len(scope.Repositories) != 0 || len(scope.Runs) != 1 || scope.Runs[0] != id {
			t.Fatal("bound task retained repository scope", scope)
		}
		if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: id, Status: stepmodel.RunPassed}); err != nil {
			t.Fatal(err)
		}
		if out := <-done; out.Status != "completed" {
			t.Fatal(out)
		}
	})
}
