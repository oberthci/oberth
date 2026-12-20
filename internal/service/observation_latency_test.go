package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// This protocol client honors the returned interval and also accepts unsolicited
// notifications. Both paths use the real service, SQLite store and HTTP handler;
// the bridge path runs the same stdio bridge as the mcp command.
func TestTaskVerdictLatency(t *testing.T) {
	t.Parallel()
	for _, bridge := range []bool{false, true} {
		for i := range 10 {
			t.Run(fmt.Sprintf("bridge=%t/case=%d", bridge, i), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) { taskVerdictLatency(t, bridge, i) })
			})
		}
	}
}

func taskVerdictLatency(t *testing.T, bridge bool, trial int) {
	t.Helper()
	f, notice := latencyFixture(t)
	now := time.Now //nolint:forbidigo // synctest supplies the clock.
	start := now()
	since := func() time.Duration { return now().Sub(start) }
	f.c.Now = func() time.Time { return at().Add(since()) }
	f.restart(t)
	who := workerCaller()
	who.CredentialID = "latency-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	requests := 0
	rt, exchange := latencyExchange(t, server.Handler(), latencyTrace{since, &requests})
	if bridge {
		exchange = latencyBridge(t, rt, f.c.Now)
	}
	notifications := 0
	sequence := 0
	call := func(method string, args map[string]any) json.RawMessage {
		sequence++
		meta := apicontract.ClientMetadata()
		meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
		args["_meta"] = meta
		params, _ := json.Marshal(args)
		t.Logf("client %s at %s", method, since())
		data := exchange(apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(fmt.Sprint(sequence)), Method: method, Params: params})
		var frame struct{ Method string }
		_ = json.Unmarshal(data, &frame)
		if frame.Method != "" {
			notifications++
		}
		return data
	}
	until := "finished"
	if trial%2 != 0 {
		until = "held"
	}
	var created struct{ Result apicontract.Task }
	if err := json.Unmarshal(call("tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": runID, "until": until}}), &created); err != nil || created.Result.TaskID == "" {
		t.Fatal("missing task", err)
	}
	// Probe the host's other task operation; this protocol returns the final
	// payload inside tasks/get and explicitly refuses tasks/result.
	var unsupported struct{ Error struct{ Code int } }
	_ = json.Unmarshal(call("tasks/result", map[string]any{"taskId": created.Result.TaskID}), &unsupported)
	if unsupported.Error.Code != -32601 {
		t.Fatalf("unexpected tasks/result contract: %s", call("tasks/result", map[string]any{"taskId": created.Result.TaskID}))
	}
	cliDone := latencyCLI(t, f, until, since)
	synctest.Wait()
	// Exercise every part of the released 30-second polling window. These
	// controlled state times are test inputs, not inferred demo timestamps.
	changeAt := time.Duration(24+trial*3) * time.Second
	if trial == 9 {
		changeAt = 601500 * time.Millisecond
	}
	changed := scheduleLatencyChange(t, f, latencyChange{changeAt, until, notice, since})
	task := created.Result
	for task.Status == "working" {
		t.Logf("announced interval %dms at %s", task.PollIntervalMS, since())
		timer := time.NewTimer(time.Duration(task.PollIntervalMS) * time.Millisecond)
		<-timer.C
		timer.Stop()
		var reply struct {
			Result apicontract.Task
			Error  any
		}
		data := call("tasks/get", map[string]any{"taskId": task.TaskID})
		if json.Unmarshal(data, &reply) != nil || reply.Error != nil || reply.Result.TaskID == "" {
			t.Fatalf("bad task reply: %s", data)
		}
		task = reply.Result
	}
	<-changed
	elapsed := since()
	wake := <-cliDone
	checkLatencyResult(t, f, task, latencyResult{changeAt, wake, elapsed, requests, notifications})
}

func latencyBridge(t *testing.T, rt http.RoundTripper, now func() time.Time) func(apicontract.MCPRequest) json.RawMessage {
	t.Helper()
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "latency")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"installation.json": `{"server_url":"https://127.0.0.1/mcp","uplink":true}`, "token": "valid"} {
		if err := client.WritePrivate(filepath.Join(profile, name), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	in, input := io.Pipe()
	output, out := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := client.Bridge(t.Context(), in, out, client.BridgeConfig{Base: base, Profile: "latency", Config: client.Config{Transport: rt, Now: now, Wait: func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-timer.C:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}})
		done <- err
		_ = in.CloseWithError(err)
		_ = out.CloseWithError(err)
	}()
	t.Cleanup(func() {
		_ = input.Close()
		_ = output.Close()
		<-done
	})
	enc, dec := json.NewEncoder(input), json.NewDecoder(output)
	return func(req apicontract.MCPRequest) json.RawMessage {
		if err := enc.Encode(req); err != nil {
			t.Fatal(err)
		}
		var data json.RawMessage
		if err := dec.Decode(&data); err != nil {
			t.Fatal(err)
		}
		return data
	}
}

type latencyTrace struct {
	since    func() time.Duration
	requests *int
}

func latencyExchange(t *testing.T, handler http.Handler, trace latencyTrace) (http.RoundTripper, func(apicontract.MCPRequest) json.RawMessage) {
	t.Helper()
	handler = apifake.BridgeLeaseHandler(handler)
	rt := reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		var req apicontract.MCPRequest
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(raw))
		_ = json.Unmarshal(raw, &req)
		// Discovery is bridge setup, outside the Task polling budget.
		if req.Method != "server/discover" {
			(*trace.requests)++
		}
		t.Logf("upstream %s at %s", req.Method, trace.since())
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})
	exchange := func(req apicontract.MCPRequest) json.RawMessage {
		data, _ := json.Marshal(req)
		r, err := http.NewRequestWithContext(t.Context(), "POST", "https://127.0.0.1/mcp", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		r.Header = req.Headers()
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer valid")
		resp, err := rt.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err = io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	return rt, exchange
}

type latencyChange struct {
	at     time.Duration
	until  string
	notice model.HeldNotice
	since  func() time.Duration
}

func scheduleLatencyChange(t *testing.T, f *fixture, input latencyChange) <-chan struct{} {
	t.Helper()
	changed := make(chan struct{})
	go func() {
		var changeErr error
		timer := time.NewTimer(input.at)
		defer timer.Stop()
		<-timer.C
		if input.until == "held" {
			input.notice.HeldSince = f.c.Now()
			listed := input.notice
			listed.Actionable = true
			f.holds.setLive(runID, []model.LiveHold{{HeldNotice: listed, PodName: "held-pod", State: "held", RemainingMS: 1200000}})
			changeErr = f.s.Held(t.Context(), input.notice)
		} else {
			changeErr = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"})
		}
		if changeErr != nil {
			t.Error(changeErr)
		}
		r, readErr := f.c.Runs.Run(t.Context(), runID)
		if readErr != nil || input.until == "finished" && r.Status != stepmodel.RunFailed {
			t.Error("state not stored", readErr)
		}
		t.Logf("store %s at %s", input.until, input.since())
		close(changed)
	}()
	return changed
}

func latencyCLI(t *testing.T, f *fixture, until string, since func() time.Duration) <-chan time.Duration {
	t.Helper()
	cli, err := f.s.PrepareWait(t.Context(), caller(), viewQuery{ID: runID, Until: until}, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	cliDone := make(chan time.Duration, 1)
	go func() {
		for {
			result, waitErr := cli(t.Context())
			if waitErr != nil {
				t.Error("CLI wait failed", waitErr)
				break
			}
			if !result.TimedOut {
				break
			}
		}
		cliDone <- since()
	}()
	return cliDone
}

type latencyResult struct {
	changeAt, wake, elapsed time.Duration
	requests, notifications int
}

func checkLatencyResult(t *testing.T, f *fixture, task apicontract.Task, result latencyResult) {
	t.Helper()
	row, err := f.c.Events.(stateport.ObservationStore).Observation(t.Context(), caller().Identity, task.TaskID)
	if err != nil || task.Status != "completed" || row.Status != "completed" {
		t.Fatal("task not complete", err, task.Status)
	}
	t.Logf("MEASURE state=%s cli-wake=%s task-end=%s client=%s lag=%s requests=%d notifications=%d", result.changeAt, result.wake, row.Updated.Sub(at()), result.elapsed, result.elapsed-result.changeAt, result.requests, result.notifications)
	// A quiet get holds for 8.9s and the client waits the advertised 1s.
	limit := 1 + int(result.changeAt/(9900*time.Millisecond))
	if result.requests-2 > limit {
		t.Errorf("task used %d gets; bounded request budget is %d", result.requests-2, limit)
	}
	if result.wake != result.changeAt {
		t.Errorf("CLI wake changed: %s, state %s", result.wake, result.changeAt)
	}
	if result.elapsed-result.changeAt >= 3*time.Second {
		t.Errorf("verdict latency %s exceeds 3s", result.elapsed-result.changeAt)
	}
}

func latencyFixture(t *testing.T) (*fixture, model.HeldNotice) {
	t.Helper()
	f, db, _, notice := realNoticeFixture(t)
	run, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	bindDeadlineRun(t, db, run)
	return f, notice
}
