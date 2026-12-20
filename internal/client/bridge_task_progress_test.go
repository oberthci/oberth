package client

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

// A working tasks/get reply sends host progress first, for any retained Task.
func TestBridgeTaskProgress(t *testing.T) {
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
