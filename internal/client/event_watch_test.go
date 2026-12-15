package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestStandingWatchTaskProgress(t *testing.T) {
	now := time.Unix(0, 0)
	start := now
	var progressTimes []time.Duration
	diagnostic := &watchProgressWriter{write: func(p []byte) (int, error) {
		if strings.Contains(string(p), "Observing CI") {
			progressTimes = append(progressTimes, now.Sub(start))
		}
		return len(p), nil
	}}
	counts := [2]int{}
	c := newProgressWatchClient(t, &now, diagnostic, &counts)
	defer c.Close()
	out, err := c.ObserveEvents(t.Context(), apicontract.EventsWaitArgs{Own: true, TimeoutS: 86400})
	if err != nil || !out.TimedOut || out.NextAfterID != 9 || counts[0] != 1 || counts[1] == 0 {
		t.Fatal(out, err, counts)
	}
	previous := time.Duration(0)
	for _, stamp := range append(progressTimes, now.Sub(start)) {
		if stamp-previous > 4*time.Minute {
			t.Fatal("task-wait progress exceeded four minutes", progressTimes)
		}
		previous = stamp
	}
	if len(progressTimes) < 3 {
		t.Fatal("no task-wait progress", progressTimes)
	}
}

func newProgressWatchClient(t *testing.T, now *time.Time, diagnostic io.Writer, counts *[2]int) *Client {
	t.Helper()
	start := *now
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if !req.SupportsTasks() {
			t.Error("missing task capability")
		}
		task := apicontract.Task{TaskID: "standing-task", Status: "working", PollIntervalMS: 1000}
		switch req.Method {
		case "tools/call":
			counts[0]++
		case "tasks/get":
			counts[1]++
			*now = now.Add(9 * time.Second)
		case apicontract.SessionEndMethod:
			return protocolResponse(r, http.StatusAccepted, nil), nil
		default:
			t.Fatal(req.Method)
		}
		if now.Sub(start) >= 10*time.Minute {
			payload, _ := json.Marshal(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{}, NextAfterID: 9}, TimedOut: true})
			task.Status = "completed"
			task.Result, _ = json.Marshal(map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": string(payload)}}, "isError": false})
		}
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": struct {
			apicontract.Task
			ResultType string `json:"resultType"`
		}{task, "task"}}), nil
	})
	c, err := New(Config{Options: Options{URL: "https://127.0.0.1"}, Transport: rt, Now: func() time.Time { return *now }, Wait: func(ctx context.Context, d time.Duration) error { *now = now.Add(d); return ctx.Err() }, Diagnostic: diagnostic})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type watchProgressWriter struct{ write func([]byte) (int, error) }

func (w *watchProgressWriter) Write(p []byte) (int, error) { return w.write(p) }

func TestStandingWatchBridgeProgress(t *testing.T) {
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": apicontract.Task{TaskID: "watch", Status: "working"}}), nil
	}))
	p := newBridgePeer(t, cfg)
	p.send("read", "tasks/get", map[string]any{"taskId": "watch", "_meta": map[string]any{"progressToken": "watch-progress"}})
	first, second := p.frame(), p.frame()
	if !bytes.Contains(first, []byte(`"notifications/progress"`)) || !bytes.Contains(first, []byte("watch-progress")) || !bytes.Contains(second, []byte(`"working"`)) {
		t.Fatal(string(first), string(second))
	}
}

func TestStandingWatchCreateRefusal(t *testing.T) {
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": `{"code":"invalid_input","reason":"Invalid timeout.","remedy":"Choose a shorter timeout."}`}}, "isError": true}}), nil
	})
	c, err := New(Config{Options: Options{URL: "https://127.0.0.1"}, Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.ObserveEvents(t.Context(), apicontract.EventsWaitArgs{TimeoutS: 86401}); err == nil || !strings.Contains(err.Error(), "Invalid timeout.") {
		t.Fatal("task refusal lost", err)
	}
}

func TestStandingWatchClientSession(t *testing.T) {
	refs := make([]string, 0, 3)
	ends := 0
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if recordWatchSession(t, req, &refs, &ends) {
			return protocolResponse(r, http.StatusAccepted, nil), nil
		}
		payload, _ := json.Marshal(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{}, NextAfterID: 9}, TimedOut: true})
		result, _ := json.Marshal(map[string]any{"resultType": "complete", "structuredContent": json.RawMessage(payload), "content": []map[string]string{{"type": "text", "text": string(payload)}}, "isError": false})
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": struct {
			apicontract.Task
			ResultType string `json:"resultType"`
		}{apicontract.Task{TaskID: "watch", Status: "completed", Result: result}, "task"}}), nil
	})
	for _, calls := range []int{2, 1} {
		c, err := New(Config{Options: Options{URL: "https://127.0.0.1"}, Transport: rt})
		if err != nil {
			t.Fatal(err)
		}
		for range calls {
			if _, err := c.ObserveEvents(t.Context(), apicontract.EventsWaitArgs{Own: true}); err != nil {
				t.Fatal(err)
			}
		}
		c.Close()
		c.Close()
	}
	if len(refs) != 3 || refs[0] != refs[1] || refs[0] == refs[2] || ends != 2 {
		t.Fatal("watch sessions were renewed or shared")
	}
}

func recordWatchSession(t *testing.T, req rpcRequest, refs *[]string, ends *int) bool {
	t.Helper()
	var ref string
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.LeaseSessionMeta], &ref)
	if len(ref) < 16 {
		t.Error("watch omitted session reference")
	}
	if req.Method == apicontract.SessionEndMethod {
		if len(req.ID) != 0 || len(*refs) == 0 || ref != (*refs)[len(*refs)-1] {
			t.Error("watch close lost its session reference")
		}
		*ends++
		return true
	}
	*refs = append(*refs, ref)
	return false
}
