package api_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func decisionTarget() apicontract.RunDecision {
	return apicontract.RunDecision{RunID: strings.Repeat("a", 32), FixSHA: strings.Repeat("b", 40), ResumedFrom: strings.Repeat("c", 32), Revision: 1}
}
func decisionFixture(t *testing.T) (*fixture, *fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision]) {
	h := &fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision]{Value: decisionTarget()}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunNext.Handler = h })
	return f, h
}

type formAnswer struct {
	Action    string
	Supported bool
}

func decisionRequest(f *fixture, id, state string, answer formAnswer) *httptest.ResponseRecorder {
	action, support := answer.Action, answer.Supported
	meta := apicontract.ClientMetadata()
	if support {
		meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"elicitation":{"form":{}}}`)
	}
	params := map[string]any{"_meta": meta, "name": "run_next", "arguments": map[string]string{"id": id}}
	if state != "" {
		params["requestState"] = state
	}
	if action != "" {
		params["inputResponses"] = map[string]any{"fresh_run": map[string]string{"action": action}}
	}
	p, _ := json.Marshal(params)
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: p}
	body, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	r.Header = wire.Headers()
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}
func decisionState(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var wire struct {
		Result struct {
			Kind  string `json:"resultType"`
			State string `json:"requestState"`
		}
	}
	if json.Unmarshal(w.Body.Bytes(), &wire) != nil || wire.Result.Kind != "input_required" || wire.Result.State == "" {
		t.Fatal(w.Body.String())
	}
	return wire.Result.State
}
func assertDecisionNoMutation(t *testing.T, f *fixture) {
	t.Helper()
	h := f.bindings.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt])
	if inputs, _, calls := h.Observed(); len(inputs) != 0 || calls != 0 {
		t.Fatal("form invoked rerun", inputs, calls)
	}
}

func TestElicitationDecision(t *testing.T) {
	for _, action := range []string{"accept", "decline", "cancel", ""} {
		t.Run(action, func(t *testing.T) { checkDecisionAction(t, action) })
	}
}

func checkDecisionAction(t *testing.T, action string) {
	t.Helper()
	f, _ := decisionFixture(t)
	target := decisionTarget()
	state := decisionState(t, decisionRequest(f, target.RunID, "", formAnswer{"", true}))
	assertDecisionNoMutation(t, f)
	w := decisionRequest(f, target.RunID, state, formAnswer{action, true})
	if action == "" {
		decisionState(t, w)
		assertDecisionNoMutation(t, f)
		return
	}
	payload, refused, _, err := apicontract.ToolPayload(w.Body.Bytes())
	if err != nil || refused {
		t.Fatal(w.Body.String(), err)
	}
	var got apicontract.RunDecision
	if json.Unmarshal(payload, &got) != nil || got.RunID != target.RunID || got.FixSHA != target.FixSHA {
		t.Fatal(string(payload))
	}
	assertDecisionNoMutation(t, f)
	checkDecisionReplay(t, f, state, w.Body.Bytes())
	if action == "accept" {
		checkExplicitRerun(t, f, target.RunID)
	}
}

func checkDecisionReplay(t *testing.T, f *fixture, state string, saved []byte) {
	t.Helper()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			reply := decisionRequest(f, decisionTarget().RunID, state, formAnswer{"accept", true})
			if !bytes.Equal(reply.Body.Bytes(), saved) {
				t.Error("replay changed the saved decision")
			}
		})
	}
	wg.Wait()
	assertDecisionNoMutation(t, f)
}

func checkExplicitRerun(t *testing.T, f *fixture, id string) {
	t.Helper()
	assertSuccess(t, rpc(f, "run_rerun", map[string]string{"id": id}))
	h := f.bindings.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt])
	if _, _, calls := h.Observed(); calls != 1 {
		t.Fatal("explicit rerun did not execute once", calls)
	}
}

func TestElicitationDecisionRejectsStaleAndForged(t *testing.T) {
	for _, mode := range []string{"args", "target", "expiry", "revoked", "capability", "restart"} {
		t.Run(mode, func(t *testing.T) {
			f, h := decisionFixture(t)
			target := decisionTarget()
			state := decisionState(t, decisionRequest(f, target.RunID, "", formAnswer{"", true}))
			id, support := target.RunID, true
			switch mode {
			case "args":
				id = strings.Repeat("d", 32)
			case "target":
				h.Value.Revision++
			case "expiry":
				f.clock.Advance(15 * time.Minute)
			case "revoked":
				f.auth.Set(admin(), publicerr.New(publicerr.Forbidden, "Revoked.", "Reconnect.", nil))
			case "capability":
				support = false
			case "restart":
				f, _ = decisionFixture(t)
			}
			w := decisionRequest(f, id, state, formAnswer{"accept", support})
			if w.Code == 200 && !strings.Contains(w.Body.String(), `"isError":true`) {
				t.Fatal("forged or stale accept succeeded", mode, w.Body.String())
			}
			assertDecisionNoMutation(t, f)
		})
	}
}

func TestUntrustedDecisionText(t *testing.T) {
	for _, text := range []string{"[inspect](https://example.com)", "\x1b[2Jaccept", strings.Repeat("a", 4096), "$(run-rerun)"} {
		f, h := decisionFixture(t)
		h.Value.RunID = text
		w := decisionRequest(f, strings.Repeat("a", 32), "", formAnswer{"", true})
		if !strings.Contains(w.Body.String(), `"isError":true`) || strings.Contains(w.Body.String(), "inputRequests") {
			t.Fatal("untrusted action data reached form", w.Body.String())
		}
		assertDecisionNoMutation(t, f)
	}
}
