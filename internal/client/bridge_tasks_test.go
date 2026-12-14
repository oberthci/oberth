package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

// A fast host asks again immediately after each response. Two independent
// observers honor a released server's two-second interval for five minutes.
func TestBridgeTaskPollCountBudget(t *testing.T) {
	for _, terminal := range []string{"completed", "failed", "cancelled"} {
		t.Run(terminal, func(t *testing.T) {
			checkTaskPollBudget(t, terminal)
		})
	}
}

func checkTaskPollBudget(t *testing.T, terminal string) {
	t.Helper()
	var mu sync.Mutex
	now := time.Unix(0, 0)
	start := now
	reads := 0
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		mu.Lock()
		reads++
		elapsed := now.Sub(start)
		mu.Unlock()
		status := "working"
		if elapsed >= 300*time.Second {
			status = terminal
		}
		task := apicontract.Task{TaskID: "observer", Status: status, PollIntervalMS: 2000}
		if status == "completed" {
			task.Result = json.RawMessage(`{"content":[{"type":"text","text":"verdict"}],"structuredContent":{},"isError":false}`)
		}
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": task})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	}))
	cfg.Config.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
		return ctx.Err()
	}
	p := newBridgePeer(t, cfg)
	verdicts := 0
	for i := 0; i < 151; i++ {
		p.send(i, "tasks/get", map[string]any{"taskId": "observer"})
		data := p.frame()
		var reply struct{ Result apicontract.Task }
		if json.Unmarshal(data, &reply) != nil {
			t.Fatal("invalid Task reply")
		}
		if reply.Result.Status == terminal {
			if bytes.Contains(data, []byte("verdict")) {
				verdicts++
			}
			break
		}
	}
	mu.Lock()
	count := reads
	elapsed := now.Sub(start)
	mu.Unlock()
	requireTaskPollBudget(t, elapsed, count)
	if terminal == "completed" && verdicts != 1 {
		t.Fatal("lost or repeated verdict", verdicts)
	}
	// With no further host request, ping fences outstanding work. The bridge
	// must not launch its own reader after a terminal observation.
	p.send("fence", "ping", nil)
	p.frame()
	mu.Lock()
	after := reads
	mu.Unlock()
	if after != count+1 {
		t.Fatal("terminal Task kept reading", count, after)
	}
	t.Logf("300s Task: %d reads; two 300s observers bound: %d", count, 2*count)
}

func TestBridgeTaskPacingCancellationAndIndependence(t *testing.T) {
	waiting := make(chan struct{})
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		id, _ := req.RoutingName()
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": apicontract.Task{TaskID: id, Status: "working", PollIntervalMS: 30000}})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	}))
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error {
		if d != 30*time.Second {
			t.Errorf("ignored advertised interval: %s", d)
		}
		close(waiting)
		<-ctx.Done()
		return ctx.Err()
	}
	p := newBridgePeer(t, cfg)
	p.send("first", "tasks/get", map[string]any{"taskId": "one"})
	p.frame()
	p.send("paced", "tasks/get", map[string]any{"taskId": "one"})
	select {
	case <-waiting:
	case <-time.After(time.Second):
		t.Fatal("no pacing")
	}
	p.send("other", "tasks/get", map[string]any{"taskId": "two"})
	if !bytes.Contains(p.frame(), []byte(`"id":"other"`)) {
		t.Fatal("pacing blocked another handle")
	}
	p.send(nil, "notifications/cancelled", map[string]any{"requestId": "paced"})
	p.send("fence", "ping", nil)
	if !bytes.Contains(p.frame(), []byte(`"id":"fence"`)) {
		t.Fatal("cancelled pacing emitted a reply")
	}
}

func TestBridgeCreatedTaskIntervalAndTerminalAuthority(t *testing.T) {
	reads := 0
	waited := make(chan time.Duration, 2)
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		var result any = map[string]any{"resultType": "task", "taskId": "created", "status": "working", "pollIntervalMs": 20000}
		envelope := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
		if req.Method == "tasks/get" {
			reads++
			envelope["result"] = apicontract.Task{TaskID: "created", Status: "completed", Result: json.RawMessage(`{"content":[{"type":"text","text":"verdict"}],"structuredContent":{},"isError":false}`)}
			if reads > 1 {
				delete(envelope, "result")
				envelope["error"] = map[string]any{"code": -32602, "message": "Authority revoked."}
			}
		}
		data, _ := json.Marshal(envelope)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	}))
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error { waited <- d; return ctx.Err() }
	p := newBridgePeer(t, cfg)
	p.tool("attach", "run_wait", map[string]any{"id": "12345678"}, nil)
	p.frame()
	p.send("finish", "tasks/get", map[string]any{"taskId": "created"})
	if !bytes.Contains(p.frame(), []byte("verdict")) {
		t.Fatal("lost completion")
	}
	select {
	case delay := <-waited:
		if delay != 20*time.Second {
			t.Fatal("creation interval ignored", delay)
		}
	default:
		t.Fatal("first read was not paced")
	}
	// Terminal state stops pacing, but must never become an authority cache.
	p.send("revoked", "tasks/get", map[string]any{"taskId": "created"})
	if !bytes.Contains(p.frame(), []byte("Authority revoked.")) {
		t.Fatal("terminal result bypassed authority")
	}
	select {
	case delay := <-waited:
		t.Fatal("terminal Task kept pacing", delay)
	default:
	}
}

func requireTaskPollBudget(t *testing.T, elapsed time.Duration, count int) {
	t.Helper()
	if elapsed < 300*time.Second || elapsed > 330*time.Second || count != 151 {
		t.Fatalf("300s fixture: reads=%d elapsed=%s", count, elapsed)
	}
}

func TestBridgeTaskPacingKeepsAdvertisedInterval(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(0, 0)
	start := now
	reads := 0
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method != "tasks/get" {
			return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}}), nil
		}
		mu.Lock()
		if elapsed := now.Sub(start); elapsed != time.Duration(reads)*time.Second {
			t.Errorf("read %d delayed to %s despite a 1s interval", reads, elapsed)
		}
		reads++
		mu.Unlock()
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": apicontract.Task{TaskID: "observer", Status: "working", PollIntervalMS: 1000}}), nil
	}))
	cfg.Config.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
		return ctx.Err()
	}
	p := newBridgePeer(t, cfg)
	for i := range 6 {
		p.send(i, "tasks/get", map[string]any{"taskId": "observer"})
		p.frame()
	}
}
