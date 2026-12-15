package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

type observationSpy struct {
	creates, reads, cancels int
	arguments               json.RawMessage
}

func (s *observationSpy) WaitTask(ctx context.Context, c apicontract.Caller, id string) (apicontract.Task, error) {
	return s.ReadTask(ctx, c, id, false)
}

func (s *observationSpy) CreateTask(_ context.Context, _ apicontract.Caller, _ string, raw json.RawMessage) (apicontract.Task, error) {
	s.creates++
	s.arguments = raw
	return apicontract.Task{TaskID: "observation-1", Status: "working", CreatedAt: time.Unix(0, 0), LastUpdatedAt: time.Unix(0, 0), TTLMS: 90000000, PollIntervalMS: 2000}, nil
}
func (s *observationSpy) ReadTask(_ context.Context, _ apicontract.Caller, _ string, cancel bool) (apicontract.Task, error) {
	s.reads++
	if cancel {
		s.cancels++
	}
	return apicontract.Task{TaskID: "observation-1", Status: "completed", Result: json.RawMessage(`{"resultType":"complete","content":[{"type":"text","text":"{}"}],"structuredContent":{},"isError":false}`)}, nil
}
func taskRequest(f *fixture, method string, params map[string]any, support bool) *httptest.ResponseRecorder {
	meta := apicontract.ClientMetadata()
	if support {
		meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
	}
	params["_meta"] = meta
	p, _ := json.Marshal(params)
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: p}
	body, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	r.Header = wire.Headers()
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func TestTaskWireAndCapability(t *testing.T) {
	spy := &observationSpy{}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Observations = spy })
	for _, support := range []bool{false, true} {
		checkTaskCreation(t, f, spy, support)
	}
	for _, method := range []string{"tasks/get", "tasks/update", "tasks/cancel"} {
		checkTaskMethod(t, f, spy, method)
	}
}

func checkTaskCreation(t *testing.T, f *fixture, spy *observationSpy, support bool) {
	t.Helper()
	w := taskRequest(f, "tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678"}}, support)
	var wire struct {
		Result struct{ ResultType, TaskID string }
		Error  *struct{ Code int }
	}
	if json.Unmarshal(w.Body.Bytes(), &wire) != nil {
		t.Fatal(w.Body.String())
	}
	if !support {
		if w.Code != 200 || wire.Error != nil || wire.Result.ResultType != "complete" || wire.Result.TaskID != "" || spy.creates != 0 {
			t.Fatal("foreground wait created a retained Task", w.Body.String())
		}
		return
	}
	if w.Code != 200 || wire.Result.ResultType != "task" || wire.Result.TaskID == "" || spy.creates != 1 {
		t.Fatal(w.Body.String())
	}
}

func checkTaskMethod(t *testing.T, f *fixture, spy *observationSpy, method string) {
	t.Helper()
	before := spy.reads
	if w := taskRequest(f, method, map[string]any{"taskId": "observation-1"}, false); w.Code != 400 || spy.reads != before {
		t.Fatal("method omitted capability check", w.Body.String())
	}
	w := taskRequest(f, method, map[string]any{"taskId": "observation-1"}, true)
	var wire struct{ Result map[string]json.RawMessage }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &wire) != nil || string(wire.Result["resultType"]) != `"complete"` {
		t.Fatal(w.Body.String())
	}
	if method == "tasks/get" && len(wire.Result["result"]) == 0 {
		t.Fatal("missing nested final result")
	}
	if method != "tasks/get" && wire.Result["taskId"] != nil {
		t.Fatal("acknowledgement includes task", w.Body.String())
	}
}

func TestPollingAndMutationsNeverCreateTasks(t *testing.T) {
	spy := &observationSpy{}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Observations = spy })
	for name, args := range map[string]map[string]any{
		"run_get":    {"id": "12345678"},
		"run_list":   {},
		"promote":    {"repo": "origin/team/widget", "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"run_resume": {"id": "12345678", "commit": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	} {
		w := taskRequest(f, "tools/call", map[string]any{"name": name, "arguments": args}, true)
		var wire struct {
			Result struct {
				ResultType, TaskID string
				IsError            bool
			}
			Error any
		}
		if json.Unmarshal(w.Body.Bytes(), &wire) != nil || w.Code != 200 || wire.Error != nil || wire.Result.IsError || wire.Result.ResultType != "complete" || wire.Result.TaskID != "" || spy.creates != 0 {
			t.Fatal("poll or mutation created a Task", name, w.Body.String())
		}
	}
}

func TestStandingWatchTaskAndBlockingLimits(t *testing.T) {
	spy := &observationSpy{}
	events := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) { c.Observations = spy; b.EventsWait.Handler = events })
	for _, seconds := range []int{0, 601, 86400} {
		w := taskRequest(f, "tools/call", map[string]any{"name": "events_wait", "arguments": map[string]any{"timeout_s": seconds}}, true)
		var q apicontract.EventsWaitArgs
		expected := seconds
		if expected == 0 {
			expected = 86400
		}
		if json.Unmarshal(spy.arguments, &q) != nil || q.TimeoutS != expected || !bytes.Contains(w.Body.Bytes(), []byte(`"resultType":"task"`)) {
			t.Fatal(w.Body.String(), q)
		}
	}
	wBlocking := taskRequest(f, "tools/call", map[string]any{"name": "events_wait", "arguments": map[string]any{"timeout_s": 86400}}, false)
	inputs, _, _ := events.Observed()
	if len(inputs) != 1 || inputs[0].TimeoutS != 600 || !bytes.Contains(wBlocking.Body.Bytes(), []byte(`"resultType":"complete"`)) {
		t.Fatal("blocking cap changed", wBlocking.Body.String(), inputs)
	}

	before := spy.creates
	w := taskRequest(f, "tools/call", map[string]any{"name": "events_wait", "arguments": map[string]any{"timeout_s": 86401}}, true)
	if spy.creates != before || !bytes.Contains(w.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatal("task limit bypass", w.Body.String())
	}
}
