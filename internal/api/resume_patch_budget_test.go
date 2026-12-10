package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestResumePatchMCPEncodedRequestBoundary(t *testing.T) {
	for _, escaped := range []bool{false, true} {
		for _, extra := range []int{0, 1} {
			checkResumePatchMCPEncodedRequestBoundary(t, escaped, extra)
		}
	}
}

func checkResumePatchMCPEncodedRequestBoundary(t *testing.T, escaped bool, extra int) {
	t.Helper()
	f := setup(t, nil)
	q, raw := resumePatchMCPInput(t, escaped, extra)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer valid")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Session-Id", "00000000000000000000000000000001")
	var wire apicontract.MCPRequest
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for name, values := range wire.Headers() {
		req.Header[name] = values
	}
	reply := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(reply, req)
	h := f.bindings.RunResume.Handler.(*fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult])
	inputs, _, calls := h.Observed()
	if extra == 0 {
		assertSuccess(t, reply)
		if calls != 1 || len(inputs) != 1 || inputs[0].Patch != q.Patch {
			t.Fatal("MCP lost bounded patch", calls)
		}
	} else if reply.Code != http.StatusRequestEntityTooLarge || calls != 0 {
		t.Fatal("oversized MCP request accepted", reply.Code, calls)
	}
}

func resumePatchMCPInput(t *testing.T, escaped bool, extra int) (apicontract.RunResumeArgs, []byte) {
	t.Helper()
	q := apicontract.RunResumeArgs{ID: "12345678", Step: "build", PodUID: "held-pod-uid", HoldGeneration: 1, Patch: "diff --git a/file b/file\nnew file mode 100644\n--- /dev/null\n+++ b/file\n@@ -0,0 +1 @@\n+\n"}
	envelope := func() []byte {
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"_meta": apicontract.ClientMetadata(), "name": "run_resume", "arguments": q}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	room := apicontract.RequestBytes + extra - len(envelope())
	payload := strings.Repeat("x", room)
	if escaped {
		payload = strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	}
	q.Patch = strings.TrimSuffix(q.Patch, "\n") + payload + "\n"
	raw := envelope()
	if len(raw) != apicontract.RequestBytes+extra {
		t.Fatal("incorrect request fixture")
	}
	return q, raw
}
