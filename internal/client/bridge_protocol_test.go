package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func protocolResponse(r *http.Request, status int, value any) *http.Response {
	data, _ := json.Marshal(value)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data)), Request: r}
}

func TestBridgeStopsAfterFirstMismatchedPoll(t *testing.T) {
	for _, code := range []int{-32020, -32022} {
		for _, status := range []int{200, 400, 503} {
			t.Run(string(mustJSON([]int{code, status})), func(t *testing.T) {
				checkBridgeMismatchedPoll(t, code, status)
			})
		}
	}
}

func checkBridgeMismatchedPoll(t *testing.T, code, status int) {
	t.Helper()
	h := server(t, fake.Bindings())
	var polls, creations atomic.Int32
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method == "tools/call" {
			creations.Add(1)
		}
		if req.Method == "tasks/get" {
			polls.Add(1)
			// An older server need not supply an actionable remedy.
			return protocolResponse(r, status, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": "MCP headers do not match."}}), nil
		}
		return handlerTransport(h).RoundTrip(r)
	}))
	var diagnostic bytes.Buffer
	cfg.Diagnostic = &diagnostic
	p := newBridgePeer(t, cfg)
	p.discover()
	p.tool("create", "run_wait", map[string]any{"id": "run1", "timeout_s": 600}, nil)
	var created struct{ Result apicontract.Task }
	if json.Unmarshal(p.frame(), &created) != nil || created.Result.TaskID == "" {
		t.Fatal("Task was not created")
	}
	for i := range 3 {
		p.send("poll"+strconv.Itoa(i), "tasks/get", map[string]any{"taskId": created.Result.TaskID})
		checkFailedProtocolTask(t, p.frame(), created.Result.TaskID, code)
	}
	p.tool("refused", "run_wait", map[string]any{"id": "run1"}, nil)
	checkProtocolRefusal(t, p.frame(), code)
	_ = p.input.Close()
	if err := <-p.done; err != nil {
		t.Fatal(err)
	}
	if polls.Load() != 1 || creations.Load() != 1 || strings.Count(diagnostic.String(), apicontract.MCPVersionRemedy) != 1 {
		t.Fatal("mismatch repeated", polls.Load(), creations.Load(), diagnostic.String())
	}
}

func checkProtocolRefusal(t *testing.T, data []byte, code int) {
	t.Helper()
	var reply struct {
		Error struct {
			Code int
			Data struct{ Reason, Remedy, Detail string }
		}
		Result any
	}
	if json.Unmarshal(data, &reply) != nil || reply.Error.Code != code || reply.Result != nil {
		t.Fatal("incompatible request was not refused", string(data))
	}
	problem := reply.Error.Data
	if publicerr.CheckMessage(problem.Reason, 40) != nil || problem.Remedy != apicontract.MCPVersionRemedy || !strings.Contains(problem.Detail, "oberth run wait <run>") {
		t.Fatal("protocol refusal lost its reason, update command or CLI fallback", string(data))
	}
}

func checkFailedProtocolTask(t *testing.T, data []byte, id string, code int) {
	t.Helper()
	var reply struct {
		ID     string
		Error  any
		Result struct {
			apicontract.Task
			Error struct {
				Code    int
				Message string
				Data    struct{ Reason, Remedy, Detail string }
			} `json:"error"`
		}
	}
	if json.Unmarshal(data, &reply) != nil || !strings.HasPrefix(reply.ID, "poll") || reply.Error != nil || reply.Result.TaskID != id || reply.Result.Status != "failed" || reply.Result.Error.Code != code {
		t.Fatal("poll did not terminate with the original mismatch code", string(data))
	}
	problem := reply.Result.Error
	if problem.Message != problem.Data.Reason || publicerr.CheckMessage(problem.Message, 40) != nil || problem.Data.Remedy != apicontract.MCPVersionRemedy || !strings.Contains(problem.Data.Detail, "oberth run wait <run>") {
		t.Fatal("missing whole reason, update command or CLI fallback", string(data))
	}
}

func TestBridgeDiscoveryRefusesIncompatibleTasks(t *testing.T) {
	for _, method := range []string{"initialize", "server/discover"} {
		for _, version := range []string{"2025-06-18", "2030-01-01"} {
			t.Run(method+version, func(t *testing.T) {
				checkBridgeIncompatibleDiscovery(t, method, version)
			})
		}
	}
}

func checkBridgeIncompatibleDiscovery(t *testing.T, method, version string) {
	t.Helper()
	var calls atomic.Int32
	p := newBridgePeer(t, bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		result := map[string]any{"protocolVersion": version}
		if method == "server/discover" {
			result = map[string]any{"supportedVersions": []string{version}}
		}
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": readBridgeRequest(r).ID, "result": result}), nil
	})))
	p.send("init", method, nil)
	if data := p.frame(); !bytes.Contains(data, []byte(`"code":-32022`)) || !bytes.Contains(data, []byte("fetch-oberth")) {
		t.Fatal("incompatible discovery was accepted", string(data))
	}
	for _, name := range []string{"run_wait", "commit_wait", "events_wait", "promote_status"} {
		p.tool(name, name, map[string]any{}, nil)
		if data := p.frame(); !bytes.Contains(data, []byte(`"code":-32022`)) || bytes.Contains(data, []byte(`"resultType":"task"`)) {
			t.Fatal("incompatible bridge created a Task", string(data))
		}
	}
	if calls.Load() != 1 {
		t.Fatal("incompatible Task request reached server", calls.Load())
	}
}

func TestBridgeTaskPollMatchingProtocolUnchanged(t *testing.T) {
	h := server(t, fake.Bindings())
	var polls atomic.Int32
	var remote []byte
	p := newBridgePeer(t, bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method != "tasks/get" {
			return handlerTransport(h).RoundTrip(r)
		}
		polls.Add(1)
		data := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"taskId": "task", "status": "working", "pollIntervalMs": 2000, "_meta": map[string]string{"opaque": "preserved"}}}
		remote, _ = json.Marshal(data)
		return protocolResponse(r, 200, data), nil
	})))
	p.discover()
	for i := range 3 {
		p.send("poll"+strconv.Itoa(i), "tasks/get", map[string]string{"taskId": "task"})
		if data := p.frame(); !bytes.Equal(data, remote) {
			t.Fatal("matching poll changed", string(data))
		}
	}
	if polls.Load() != 3 {
		t.Fatal("matching polls stopped", polls.Load())
	}
}

func TestCLIMismatchUsesSameRemedyWithoutRetry(t *testing.T) {
	if !strings.Contains(apicontract.MCPVersionRemedy, "sh <skill-directory>/fetch-oberth --force <version>") {
		t.Fatal("existing clients need the fetcher's documented replacement command")
	}
	for _, code := range []int{-32020, -32022} {
		var calls atomic.Int32
		c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return protocolResponse(r, 503, map[string]any{"jsonrpc": "2.0", "id": readBridgeRequest(r).ID, "error": map[string]any{"code": code, "message": "Protocol mismatch."}}), nil
		}), nil)
		_, _, err := c.Call(t.Context(), definition(t, "run_wait"), json.RawMessage(`{"id":"run1"}`))
		if err == nil || publicerr.Classify(err).Remedy() != apicontract.MCPVersionRemedy || publicerr.CheckMessage(publicerr.Classify(err).Reason(), 40) != nil || calls.Load() != 1 {
			t.Fatal("CLI mismatch remedy diverged or retried", err, calls.Load())
		}
	}
}

func TestBridgeLegacyInitializeRefusesTaskWithoutMetadata(t *testing.T) {
	var calls atomic.Int32
	p := newBridgePeer(t, bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": readBridgeRequest(r).ID, "result": map[string]any{"protocolVersion": "2025-06-18"}}), nil
	})))
	// Legacy hosts keep capabilities on the initialized session, not each request.
	for _, wire := range []string{
		`{"jsonrpc":"2.0","id":"legacy-init","method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":"legacy-tool","method":"tools/call","params":{"name":"run_wait","arguments":{"id":"run1"}}}`,
	} {
		if _, err := io.WriteString(p.input, wire+"\n"); err != nil {
			t.Fatal(err)
		}
		if data := p.frame(); !bytes.Contains(data, []byte(`"code":-32022`)) || !bytes.Contains(data, []byte("fetch-oberth")) {
			t.Fatal("legacy bridge was not refused", string(data))
		}
	}
	if calls.Load() != 1 {
		t.Fatal("legacy host created an incompatible Task", calls.Load())
	}
}

func TestBridgeProbeMismatchDoesNotPoisonTasks(t *testing.T) {
	for _, method := range []string{"ping", "initialize", "tools/list"} {
		for _, code := range []int{-32020, -32022} {
			t.Run(method+strconv.Itoa(code), func(t *testing.T) {
				checkBridgeProbeMismatch(t, method, code)
			})
		}
	}
}

func checkBridgeProbeMismatch(t *testing.T, method string, code int) {
	t.Helper()
	h := server(t, fake.Bindings())
	var polls atomic.Int32
	p := newBridgePeer(t, bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method == method {
			return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": "probe mismatch"}}), nil
		}
		if req.Method == "tasks/get" {
			polls.Add(1)
		}
		return handlerTransport(h).RoundTrip(r)
	})))
	wire := map[string]any{"jsonrpc": "2.0", "id": "probe", "method": method}
	if method == "initialize" {
		wire["params"] = map[string]any{"protocolVersion": "2025-06-18"}
	}
	if _, err := p.input.Write(append(mustJSON(wire), '\n')); err != nil {
		t.Fatal(err)
	}
	data := p.frame()
	if !bytes.Contains(data, []byte("probe mismatch")) || !bytes.Contains(data, []byte(strconv.Itoa(code))) {
		t.Fatal("probe error changed", string(data))
	}
	p.tool("create", "run_wait", map[string]any{"id": "run1", "timeout_s": 600}, nil)
	var created struct{ Result apicontract.Task }
	if json.Unmarshal(p.frame(), &created) != nil || created.Result.TaskID == "" {
		t.Fatal("probe poisoned Task creation")
	}
	p.send("poll", "tasks/get", map[string]any{"taskId": created.Result.TaskID})
	var polled struct{ Result apicontract.Task }
	if json.Unmarshal(p.frame(), &polled) != nil || polled.Result.TaskID != created.Result.TaskID || polls.Load() != 1 {
		t.Fatal("probe poisoned Task polling")
	}
}
