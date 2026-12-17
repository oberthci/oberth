package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func nativeRefusalStatus(t *testing.T) (*heldStatusFixture, model.LiveHold) {
	t.Helper()
	f := newHeldStatusFixture(t)
	pod := f.config.Pods.(*argofake.Pods).Object
	pod.Spec.ActiveDeadlineSeconds = new(int64(1))
	pod.Status.StartTime = new(meta.NewTime(f.owner.c.clock.Now().Add(-500 * time.Millisecond)))
	f.observe(t)
	rows, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 1 || rows[0].Actionable || rows[0].Reason != "native deadline too soon" {
		t.Fatal("native observer did not produce lasting refusal", rows, err)
	}
	return f, rows[0]
}

func refusalNow() time.Time { return time.Now() } //nolint:forbidigo // Called only inside synctest.

func frozenRefusalStatus(t *testing.T, seed *heldStatusFixture) *heldStatusFixture {
	t.Helper()
	origin, start := seed.owner.c.clock.Now(), refusalNow()
	now := func() time.Time { return origin.Add(refusalNow().Sub(start)) }
	f := heldStatusForStore(t, &heldStatusFixture{owner: seed.owner, config: seed.config, now: now}, seed.run.ID, seed.owner.c.store)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.owner.native.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.publish(seed.observed)
	return f
}

type refusalWaitCalls struct {
	waits, lists int
	until        []string
	known        [][]string
}

func countedRefusalBindings(t *testing.T, f *heldStatusFixture, calls *refusalWaitCalls) apicontract.Bindings {
	bindings := f.svc.Bindings()
	wait, list := bindings.RunWait.Handler, bindings.RunHoldList.Handler
	bindings.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(ctx context.Context, c apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		calls.waits++
		if calls.waits > 3 {
			t.Fatal("extra wait request", calls.waits)
		}
		calls.until = append(calls.until, q.Until)
		calls.known = append(calls.known, q.AfterHolds)
		return wait.Prepare(ctx, c, q)
	})
	bindings.RunHoldList.Handler = apicontract.HandlerFunc[apicontract.RunHoldListArgs, apicontract.HoldPage](func(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldListArgs) (apicontract.Call[apicontract.HoldPage], error) {
		calls.lists++
		return list.Prepare(ctx, c, q)
	})
	return bindings
}

func TestRunWaitLastingRefusalCLI(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			seed, h := nativeRefusalStatus(t)
			synctest.Test(t, func(t *testing.T) { checkNativeRefusalCLI(t, frozenRefusalStatus(t, seed), h, format) })
		})
	}
}

func checkNativeRefusalCLI(t *testing.T, f *heldStatusFixture, h model.LiveHold, format string) {
	t.Helper()
	calls := &refusalWaitCalls{}
	app, out, diagnostic := fixtureCaller(t, countedRefusalBindings(t, f, calls), refusalCaller(f))
	app.config.Now = refusalNow
	app.config.Wait = func(context.Context, time.Duration) error { t.Fatal("unexpected polling sleep"); return nil }
	start := refusalNow()
	args := []string{"run", "wait", f.run.ID, "--until", "held", "--timeout-s", "3"}
	if format == "json" {
		args = append(args, "--json")
	}
	code := app.run(t.Context(), args)
	if code != 0 || refusalNow().Sub(start) != 0 {
		t.Fatal("lasting refusal was delayed or polled", code, calls, out.String(), diagnostic.String())
	}

	calls.require(t, 1, 1)
	requireRefusalCLIOutput(t, format, out.Bytes(), h)
	checkRefusalContinuation(t, app, h, calls)
}

func refusalCaller(f *heldStatusFixture) apicontract.Caller {
	who := f.caller()
	who.CredentialID = "operator"
	return who
}

func (calls *refusalWaitCalls) require(t *testing.T, waits, lists int) {
	t.Helper()
	if calls.waits != waits || calls.lists != lists {
		t.Fatal("wrong request count", calls, waits, lists)
	}
}

func requireRefusalCLIOutput(t *testing.T, format string, data []byte, h model.LiveHold) {
	t.Helper()
	if format == "json" {
		var result apicontract.WaitResult
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		requireRefusalResult(t, result, h)
		return
	}
	text := string(data)
	if !strings.Contains(text, h.Reason) || !strings.Contains(text, waitHoldKey(h.HeldNotice)) || strings.Contains(text, "next: oberth run resume ") {
		t.Fatal("text lost refusal/identity or offered resume", text)
	}
}

func checkRefusalContinuation(t *testing.T, app application, h model.LiveHold, calls *refusalWaitCalls) {
	t.Helper()
	out := app.out.(*bytes.Buffer)
	out.Reset()
	previous, _ := json.Marshal([]string{waitHoldKey(h.HeldNotice)})
	start := refusalNow()
	args := []string{"run", "wait", h.RunID, "--until", "held", "--timeout-s", "3", "--after-holds", string(previous), "--json"}
	code := app.run(t.Context(), args)
	var next apicontract.WaitResult
	if err := json.Unmarshal(out.Bytes(), &next); err != nil {
		t.Fatal(err, out.String())
	}
	if code != 0 || !next.TimedOut || len(next.HeldNotices) != 0 || refusalNow().Sub(start) != 3*time.Second {
		t.Fatal("known refusal repeated or missed deadline", code, next, refusalNow().Sub(start), app.diagnostic)
	}
	calls.require(t, 3, 2)
	if !reflect.DeepEqual(calls.until, []string{"held", "held", "held"}) {
		t.Fatal("continuation changed the requested condition", calls.until)
	}
	if !reflect.DeepEqual(calls.known, [][]string{nil, nil, {waitHoldKey(h.HeldNotice)}}) {
		t.Fatal("continuation did not retain caller identities", calls.known)
	}
	t.Log("first refusal: 0s, 1 wait + 1 list; continuation: 3s, 2 held waits + 1 list, 0 polling sleeps")
}

func requireRefusalResult(t *testing.T, result apicontract.WaitResult, h model.LiveHold) {
	t.Helper()
	if result.Run == nil || result.Run.DisplayReason != h.Reason || result.TimedOut || len(result.HeldNotices) != 1 {
		t.Fatal("missing refusal", result)
	}
	got := result.HeldNotices[0]
	if got.RunID != h.RunID || waitHoldKey(got) != waitHoldKey(h.HeldNotice) || strings.Contains(nextStepText(result.Run.Next), "run resume") {
		t.Fatal("wrong refusal identity or resume advice", result)
	}
}

func TestTaskLastingRefusalNativeContinuation(t *testing.T) {
	seed, h := nativeRefusalStatus(t)
	synctest.Test(t, func(t *testing.T) {
		f := frozenRefusalStatus(t, seed)
		requests := 0
		call := refusalTaskClient(t, f, &requests)
		args := apicontract.RunWaitArgs{ID: f.run.ID, Until: "held", TimeoutS: 3}
		first := call("tools/call", map[string]any{"name": "run_wait", "arguments": args})
		result := call("tasks/get", map[string]any{"taskId": first.TaskID})
		requireRefusalResult(t, refusalTaskPayload(t, result), h)
		raw, _ := json.Marshal(refusalTaskPayload(t, result))
		display, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Params: json.RawMessage(`{"taskId":"` + result.TaskID + `"}`), Result: raw})
		_, recipe, found := strings.Cut(display, "Next hold: run_wait ")
		if !ok || !found || strings.Contains(display, "Next hold: oberth") {
			t.Fatal("native Task lost its continuation", display)
		}
		if err := json.Unmarshal([]byte(strings.Split(recipe, "\n")[0]), &args); err != nil || args.AfterTask != first.TaskID {
			t.Fatal("native Task continuation cannot be parsed", display, err)
		}
		args.TimeoutS = 3
		next := call("tools/call", map[string]any{"name": "run_wait", "arguments": args})
		start := refusalNow()
		final := call("tasks/get", map[string]any{"taskId": next.TaskID})
		payload := refusalTaskPayload(t, final)
		if !payload.TimedOut || len(payload.HeldNotices) != 0 || refusalNow().Sub(start) != 3*time.Second || requests != 4 {
			t.Fatal("MCP continuation repeated refusal or missed deadline", payload, requests, refusalNow().Sub(start))
		}
	})
}

func refusalTaskClient(t *testing.T, f *heldStatusFixture, requests *int) func(string, map[string]any) apicontract.Task {
	t.Helper()
	registry, err := api.Builtin(f.svc.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	server, err := api.New(api.Config{Observations: f.svc, Registry: registry, Auth: apifake.NewAuth(refusalCaller(f)), Runtime: apifake.NewClock().Runtime(), Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return func(method string, args map[string]any) apicontract.Task {
		*requests++
		metadata := apicontract.ClientMetadata()
		metadata[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
		args["_meta"] = metadata
		params, _ := json.Marshal(args)
		wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: method, Params: params}
		body, _ := json.Marshal(wire)
		request := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(body)))
		request.Header = wire.Headers()
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer valid")
		reply := response{httptest.NewRecorder()}
		server.Handler().ServeHTTP(reply, request)
		var decoded struct {
			Result apicontract.Task
			Error  json.RawMessage
		}
		if err := json.Unmarshal(reply.Body.Bytes(), &decoded); err != nil || len(decoded.Error) > 0 || decoded.Result.TaskID == "" {
			t.Fatal("invalid MCP task response", reply.Body.String(), err)
		}
		return decoded.Result
	}
}

func refusalTaskPayload(t *testing.T, task apicontract.Task) apicontract.WaitResult {
	t.Helper()
	var envelope struct {
		StructuredContent apicontract.WaitResult `json:"structuredContent"`
	}
	if task.Status != "completed" {
		t.Fatal("task not complete", task)
	}
	if err := json.Unmarshal(task.Result, &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.StructuredContent
}
