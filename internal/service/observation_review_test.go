package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func rvNow() time.Time {
	return time.Now() //nolint:forbidigo // synctest supplies the clock.
}

func rvTaskWire(method string, params map[string]any) apicontract.MCPRequest {
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
	params["_meta"] = meta
	raw, _ := json.Marshal(params)
	requestID, _ := json.Marshal(method)
	return apicontract.MCPRequest{JSONRPC: "2.0", ID: requestID, Method: method, Params: raw}
}

func TestRVReleasedBridgeTaskGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := latencyFixture(t)
		start := rvNow()
		f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
		f.restart(t)
		who := workerCaller()
		who.CredentialID = "review"
		srv := serviceHTTPServer(t, f, apifake.NewAuth(who))
		requests := 0
		rt, _ := latencyExchange(t, srv.Handler(), latencyTrace{func() time.Duration { return rvNow().Sub(start) }, &requests})
		exchange := latencyBridge(t, rt, f.c.Now)
		var created struct{ Result apicontract.Task }
		_ = json.Unmarshal(exchange(rvTaskWire("tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": runID}})), &created)
		if created.Result.TaskID == "" {
			t.Fatal("no task")
		}
		changed := make(chan struct{})
		go func() {
			<-time.NewTimer(120 * time.Second).C
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
				t.Error(err)
			}
			close(changed)
		}()
		data := exchange(rvTaskWire("tasks/get", map[string]any{"taskId": created.Result.TaskID}))
		elapsed := rvNow().Sub(start)
		if elapsed > 11*time.Second {
			t.Errorf("task read exceeded released request budget: %s", elapsed)
		}
		var reply struct {
			Result apicontract.Task
			Error  json.RawMessage
		}
		_ = json.Unmarshal(data, &reply)
		<-changed
		durable, err := f.s.ReadTask(t.Context(), who, created.Result.TaskID, false)
		t.Logf("first get returned at %s; status=%s error=%s; durable status after finish=%s err=%v", elapsed, reply.Result.Status, reply.Error, durable.Status, err)
		if len(reply.Error) > 0 || reply.Result.TaskID == "" {
			t.Error("released bridge lost task status on a quiet two-minute run")
		}
	})
}

type rvStuckRun struct {
	service.RunStore
	started, expired, release chan struct{}
	pass                      atomic.Bool
}

func (r *rvStuckRun) Run(ctx context.Context, id string) (stateport.Run, error) {
	if r.pass.Load() {
		return r.RunStore.Run(ctx, id)
	}
	close(r.started)
	<-ctx.Done()
	close(r.expired)
	<-r.release
	return stateport.Run{}, ctx.Err()
}

func TestRVTaskEvaluationDeliveryBound(t *testing.T) {
	for _, afterChange := range []bool{false, true} {
		t.Run(fmt.Sprintf("after-change=%t", afterChange), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTaskEvaluationDeliveryBound(t, afterChange) })
		})
	}
}

func checkTaskEvaluationDeliveryBound(t *testing.T, afterChange bool) {
	t.Helper()
	f, db, _, _ := realNoticeFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	slow := &rvStuckRun{RunStore: db, started: make(chan struct{}), expired: make(chan struct{}), release: make(chan struct{})}
	slow.pass.Store(afterChange)
	f.c.Runs = slow
	f.restart(t)
	who := workerCaller()
	who.CredentialID = "review"
	srv := serviceHTTPServer(t, f, apifake.NewAuth(who))
	wire := rvTaskWire("tasks/get", map[string]any{"taskId": task.TaskID})
	raw, _ := json.Marshal(wire)
	req := httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(raw)).WithContext(t.Context())
	req.Header = wire.Headers()
	req.Header.Set("Authorization", "Bearer valid")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	start := rvNow()
	go func() { srv.Handler().ServeHTTP(w, req); close(done) }()
	if afterChange {
		synctest.Wait()
		<-time.NewTimer(time.Second).C
		slow.pass.Store(false)
		if err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID}, Dedupe: "slow-wake"}}); err != nil {
			t.Fatal(err)
		}
	}
	<-slow.started
	<-slow.expired
	synctest.Wait()
	t.Logf("evaluation context expired at %s; HTTP reply bytes=%d", rvNow().Sub(start), w.Body.Len())
	if rvNow().Sub(start) != 9900*time.Millisecond {
		t.Errorf("reply budget expired at %s", rvNow().Sub(start))
	}
	if w.Body.Len() == 0 {
		t.Error("ten-second evaluation expiry retained caller connection")
	}
	close(slow.release)
	<-done
}

// Sample the hour-long load's steady rate instead of repeating identical cycles.
func TestRVTwentyAgentsOneHour(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) { checkTaskLoadRate(t, 40) })
}

func TestRVOneAgentOneHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { checkTaskLoadRate(t, 2) })
}

func checkTaskLoadRate(t *testing.T, waits int) {
	t.Helper()

	f, reads := meteredTaskFixture(t)
	start := rvNow()
	f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
	f.restart(t)
	who := workerCaller()
	who.CredentialID = "review"
	srv := serviceHTTPServer(t, f, apifake.NewAuth(who))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observers := make([]rvLoadObserver, waits)
	for i := range observers {
		observers[i].task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "finished"})
	}
	reads.Store(0)
	var wg sync.WaitGroup
	for i := range observers {
		wg.Go(func() { rvPollTask(ctx, t, srv.Handler(), &observers[i]) })
	}
	synctest.Wait()
	// Let the first 1s poll + 8.9s held reply finish before sampling.
	<-time.NewTimer(10 * time.Second).C
	synctest.Wait()
	// Each equal window covers ten complete 9.9s cycles. Measuring both
	// windows checks that the quiet-task rate stays constant after startup.
	const window = 99 * time.Second
	previousReads := reads.Load()
	previousGets := make([]int64, waits)
	for i := range observers {
		previousGets[i] = observers[i].gets.Load()
	}
	for sample := range 2 {
		<-time.NewTimer(window).C
		synctest.Wait()
		var total int64
		for i := range observers {
			gets := observers[i].gets.Load() - previousGets[i]
			if gets != 10 {
				t.Errorf("window %d task %d: gets=%d, want 10", sample, i, gets)
			}
			previousGets[i] += gets
			total += gets
		}
		statements := reads.Load() - previousReads
		previousReads += statements
		requestsPerMinute := float64(total) / float64(waits/2) / window.Minutes()
		readsPerMinute := float64(statements) / float64(waits/2) / window.Minutes()
		if readsPerMinute > 280 {
			t.Errorf("window %d per-agent/min: SQL reads=%.6f (max 280)", sample, readsPerMinute)
		}
		t.Logf("window %d (%s): %d agents x 2 tasks, gets=%d per-agent/min=%.6f; SQL reads=%d per-agent/min=%.6f", sample, window, waits/2, total, requestsPerMinute, statements, readsPerMinute)
	}
	cancel()
	wg.Wait()
	for i := range observers {
		o := &observers[i]
		durable, err := f.s.ReadTask(t.Context(), who, o.task.TaskID, false)
		if err != nil || durable.TaskID != o.task.TaskID || durable.Status != "working" {
			t.Errorf("lost task %s: %+v, %v", o.task.TaskID, durable, err)
		}
	}
}

type rvLoadObserver struct {
	task apicontract.Task
	gets atomic.Int64
}

func rvPollTask(ctx context.Context, t *testing.T, handler http.Handler, observer *rvLoadObserver) {
	t.Helper()
	for ctx.Err() == nil {
		select {
		case <-time.NewTimer(time.Duration(observer.task.PollIntervalMS) * time.Millisecond).C:
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		wire := rvTaskWire("tasks/get", map[string]any{"taskId": observer.task.TaskID})
		raw, _ := json.Marshal(wire)
		req := httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(raw)).WithContext(ctx)
		req.Header = wire.Headers()
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Content-Type", "application/json")
		observer.gets.Add(1)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if ctx.Err() != nil {
			return
		}
		var out struct {
			Result apicontract.Task
			Error  json.RawMessage
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Result.TaskID != observer.task.TaskID || len(out.Error) > 0 {
			t.Errorf("observer response: %s", w.Body.String())
			return
		}
		if out.Result.Status != "working" {
			t.Errorf("quiet task became %s", out.Result.Status)
			return
		}
		if out.Result.PollIntervalMS != 1000 {
			t.Errorf("task poll interval=%dms, want 1000ms", out.Result.PollIntervalMS)
			return
		}
		observer.task = out.Result
	}
}

func TestRVTaskSurvivesHTTPDrainAndDatabaseReopen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, db, path, _ := realNoticeFixture(t)
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
		who := workerCaller()
		who.CredentialID = "review"
		srv := serviceHTTPServer(t, f, apifake.NewAuth(who))
		wire := rvTaskWire("tasks/get", map[string]any{"taskId": task.TaskID})
		raw, _ := json.Marshal(wire)
		req := httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(raw)).WithContext(t.Context())
		req.Header = wire.Headers()
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { srv.Handler().ServeHTTP(w, req); close(done) }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("quiet request did not wait")
		default:
		}
		srv.BeginDrain()
		<-done
		var interrupted struct {
			Result apicontract.Task
			Error  json.RawMessage
		}
		_ = json.Unmarshal(w.Body.Bytes(), &interrupted)
		if len(interrupted.Error) > 0 || interrupted.Result.Status != "working" {
			t.Fatalf("drain reply: %s", w.Body.String())
		}
		if err := f.s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		row, err := db.Observation(t.Context(), who.Actor.Identity, task.TaskID)
		if err != nil || row.Status != "working" {
			t.Fatal("drain lost durable task", err, row.Status)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		reopenNoticeStore(t, f, path)
		if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
			t.Fatal(err)
		}
		resumed := serviceHTTPServer(t, f, apifake.NewAuth(who))
		w = httptest.NewRecorder()
		req = httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(raw)).WithContext(t.Context())
		req.Header = wire.Headers()
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Content-Type", "application/json")
		resumed.Handler().ServeHTTP(w, req)
		var result struct{ Result apicontract.Task }
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		if result.Result.Status != "completed" {
			t.Fatalf("reopened task: %s", w.Body.String())
		}
		t.Log("idle HTTP read returned working during drain; durable task stayed working; reopened server returned completed for the same task")
	})
}

// Count real SQLite reader statements, excluding fixture setup and task creation.
func meteredTaskFixture(t *testing.T) (*fixture, *atomic.Int64) {
	t.Helper()
	f, db, path, _ := realNoticeFixture(t)
	if err := f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reads := new(atomic.Int64)
	reopened, err := store.Open(t.Context(), path, store.Options{Clock: func() time.Time { return f.c.Now() }, Protocol: stateport.DefaultProtocol(), ReadStatement: func() { reads.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	useNoticeStore(t, f, reopened)
	return f, reads
}
