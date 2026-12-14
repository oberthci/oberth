package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

type taskHooks struct {
	Create  func(context.Context, apicontract.Caller, string, json.RawMessage) (apicontract.Task, error)
	Read    func(context.Context, apicontract.Caller, string, bool) (apicontract.Task, error)
	Cancels atomic.Int64
}

func (h *taskHooks) WaitTask(ctx context.Context, c apicontract.Caller, id string) (apicontract.Task, error) {
	return h.ReadTask(ctx, c, id, false)
}

func (h *taskHooks) CreateTask(ctx context.Context, c apicontract.Caller, name string, raw json.RawMessage) (apicontract.Task, error) {
	if h.Create != nil {
		return h.Create(ctx, c, name, raw)
	}
	return apicontract.Task{TaskID: "observer-one", Status: "working", TTLMS: 90000000}, nil
}
func (h *taskHooks) ReadTask(ctx context.Context, c apicontract.Caller, id string, cancel bool) (apicontract.Task, error) {
	if cancel {
		h.Cancels.Add(1)
	}
	return h.Read(ctx, c, id, cancel)
}
func taskWireRequest(method string, params map[string]any, ctx context.Context) *http.Request {
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
	params["_meta"] = meta
	p, _ := json.Marshal(params)
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: p}
	body, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body)).WithContext(ctx)
	r.Header = wire.Headers()
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	return r
}
func createdTaskID(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var wire struct{ Result apicontract.Task }
	if json.Unmarshal(w.Body.Bytes(), &wire) != nil || wire.Result.TaskID == "" {
		t.Fatal("missing Task handle", w.Body.String())
	}
	return wire.Result.TaskID
}
func checkTaskRequestInterruption(t *testing.T, drain bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		hooks := &taskHooks{Read: func(ctx context.Context, _ apicontract.Caller, _ string, _ bool) (apicontract.Task, error) {
			close(started)
			<-ctx.Done()
			return apicontract.Task{}, ctx.Err()
		}}
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Observations = hooks })
		id := createdTaskID(t, rpc(f, "run_wait", map[string]string{"id": "12345678"}))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := taskWireRequest("tasks/get", map[string]any{"taskId": id}, ctx)
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); f.server.Handler().ServeHTTP(w, r) }()
		<-started
		if drain {
			f.server.BeginDrain()
		} else {
			cancel()
		}
		synctest.Wait()
		select {
		case <-done:
		default:
			cancel()
			<-done
			t.Fatal("request retained its observer read")
		}
		if hooks.Cancels.Load() != 0 {
			t.Fatal("request interruption cancelled the durable Task")
		}
		if drain && !strings.Contains(w.Body.String(), `"code":-32001`) {
			t.Fatal("drain lost its restart refusal", w.Body.String())
		}
	})
}

func runReadBody() string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_get","arguments":{"id":"12345678"}}}`
}
