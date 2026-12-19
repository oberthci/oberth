package client

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestResumePatchBridgeEncodedRequestBoundary(t *testing.T) {
	for _, escaped := range []bool{false, true} {
		for _, extra := range []int{0, 1} {
			checkResumePatchBridgeEncodedRequestBoundary(t, escaped, extra)
		}
	}
}

func checkResumePatchBridgeEncodedRequestBoundary(t *testing.T, escaped bool, extra int) {
	t.Helper()
	bindings := fake.Bindings()
	handler := server(t, bindings)
	transport := handlerTransport(handler)
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientHostMeta], _ = json.Marshal(shortIssueHost(host))
	meta[apicontract.LeaseSessionMeta], _ = json.Marshal(rand.Text())
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(os.Getenv("OBERTH_AGENT"))
	q, raw := resumePatchBridgeInput(t, escaped, extra, meta)
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		var wire apicontract.MCPRequest
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Fatal(err)
		}
		if wire.Method == "tools/call" && len(body) != apicontract.RequestBytes {
			t.Errorf("bridge changed bounded wire size: %d", len(body))
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		return transport.RoundTrip(r)
	}))
	peer := newBridgePeer(t, cfg)
	checkResumePatchBridgeReply(t, peer, raw, extra)
	h := bindings.RunResume.Handler.(*fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult])
	inputs, _, calls := h.Observed()
	if extra == 0 {
		if calls != 1 || len(inputs) != 1 || inputs[0].Patch != q.Patch {
			t.Fatal("bridge lost bounded patch", calls)
		}
	} else if calls != 0 {
		t.Fatal("oversized bridge frame dispatched", calls)
	}
}

func resumePatchBridgeInput(t *testing.T, escaped bool, extra int, meta map[string]json.RawMessage) (apicontract.RunResumeArgs, []byte) {
	t.Helper()
	q := apicontract.RunResumeArgs{ID: "12345678", Step: "build", PodUID: "held-pod-uid", HoldGeneration: 1, Patch: "diff --git a/file b/file\nnew file mode 100644\n--- /dev/null\n+++ b/file\n@@ -0,0 +1 @@\n+\n"}
	envelope := func() []byte {
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"_meta": meta, "name": "run_resume", "arguments": q}})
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

func checkResumePatchBridgeReply(t *testing.T, peer *bridgePeer, raw []byte, extra int) {
	t.Helper()
	// The peer is initialized by valid version/capability metadata on the call.
	_, writeErr := peer.input.Write(append(raw, '\n'))
	if extra == 0 {
		if writeErr != nil {
			t.Fatal(writeErr)
		}
		select {
		case reply, ok := <-peer.frames:
			if !ok {
				t.Fatal("bridge stopped", <-peer.done)
			}
			if bytes.Contains(reply, []byte(`"error":`)) || bytes.Contains(reply, []byte(`"isError":true`)) {
				t.Fatalf("bounded bridge patch refused: %s", reply)
			}
		case err := <-peer.done:
			t.Fatal("bridge stopped", err)
		}
	} else {
		if err := <-peer.done; err == nil {
			t.Fatal("oversized bridge frame accepted", writeErr)
		}
	}
}
