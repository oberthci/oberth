package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestTaskReadRecoveryKeepsHandle(t *testing.T) {
	for _, rpc := range []bool{false, true} {
		t.Run(fmt.Sprint(rpc), func(t *testing.T) { checkTaskReadRecovery(t, rpc) })
	}
}

func checkTaskReadRecovery(t *testing.T, rpc bool) {
	t.Helper()
	creates, reads, retries := 0, 0, 0
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		var wire apicontract.MCPRequest
		if json.NewDecoder(r.Body).Decode(&wire) != nil || !wire.SupportsTasks() {
			t.Fatal("missing Tasks metadata")
		}
		result := `{"resultType":"task","taskId":"observer-one","status":"working","pollIntervalMs":2000}`
		status := 200
		if wire.Method == "tools/call" {
			creates++
		} else {
			reads++
			if r.Header.Get("Mcp-Name") != "observer-one" {
				t.Fatal("retry changed task routing")
			}
			result = `{"resultType":"complete","taskId":"observer-one","status":"completed","result":{"resultType":"complete","content":[{"type":"text","text":"{}"}],"structuredContent":{},"isError":false}}`
			if reads == 1 {
				status = 503
				result = `null`
			}
		}
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":%s}`, result)
		if status == 503 && rpc {
			status = 200
			body = `{"jsonrpc":"2.0","id":1,"error":{"code":-32001,"message":"Server restarting.","data":{"code":"unavailable","reason":"Server restarting.","remedy":"Retry this observation."}}}`
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	remote := testClient(t, transport, func(context.Context, time.Duration) error { retries++; return nil })
	defer remote.Close()
	if _, refused, err := remote.Call(t.Context(), definition(t, "run_wait"), json.RawMessage(`{"id":"12345678"}`)); err != nil || refused {
		t.Fatal(err, refused)
	}
	if [3]int{creates, reads, retries} != [3]int{1, 2, 1} {
		t.Fatal("recovery recreated the observation", creates, reads, retries)
	}
}

func TestTaskReadExpiredRemedy(t *testing.T) {
	transport := roundTrip(func(*http.Request) (*http.Response, error) {
		body := `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Observation expired.","data":{"code":"invalid_input","reason":"Observation expired.","remedy":"Read the target and attach a new observation."}}}`
		return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	remote := testClient(t, transport, nil)
	defer remote.Close()
	if _, err := remote.taskRequest(t.Context(), "tasks/get", "expired"); err == nil || !strings.Contains(err.Error(), "Observation expired.") {
		t.Fatal("expiry lost its reattachment remedy", err)
	}
}
