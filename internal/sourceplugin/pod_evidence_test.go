package sourceplugin

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestPodEvidenceClientRequiresDurableAcknowledgement(t *testing.T) {
	for _, status := range []int{204, 200, 401, 403, 502, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			client := ruleLoadClient(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != sourcedelivery.PodEvidencePath || r.Method != http.MethodPost || r.Header.Get("Authorization") == "" {
					t.Fatal("unbound registration", r.URL, r.Method)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || len(body) != 0 {
					t.Fatal("client sent selectors", string(body), err)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			})
			client.endpoint += sourcedelivery.LoadPath
			client.wait = func(context.Context, time.Duration) error { return context.Canceled }
			err := client.RegisterPod(t.Context())
			if (err == nil) != (status == 204) || calls != 1 {
				t.Fatal("incorrect registration acknowledgement", err, calls)
			}
		})
	}
}
