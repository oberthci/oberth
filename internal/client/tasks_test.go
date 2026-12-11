package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestForegroundWaitRecoveryRetainsNoTask(t *testing.T) {
	for _, name := range []string{"run_wait", "commit_wait", "promote_status", "events_wait"} {
		t.Run(name, func(t *testing.T) {
			calls, retries := 0, 0
			transport := roundTrip(func(r *http.Request) (*http.Response, error) {
				var wire apicontract.MCPRequest
				if json.NewDecoder(r.Body).Decode(&wire) != nil || wire.SupportsTasks() || wire.Method != "tools/call" {
					t.Fatal("foreground wait requested a retained Task")
				}
				calls++
				status := 200
				body := `{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete","structuredContent":{},"content":[{"type":"text","text":"{}"}]}}`
				if calls == 1 {
					status = 503
					body = `{}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			remote := testClient(t, transport, func(context.Context, time.Duration) error { retries++; return nil })
			if _, refused, err := remote.Call(t.Context(), definition(t, name), json.RawMessage(`{"id":"12345678"}`)); err != nil || refused {
				t.Fatal(err, refused)
			}
			if calls != 2 || retries != 1 {
				t.Fatal("foreground recovery lost its bounded read retry", calls, retries)
			}
		})
	}
}
