package secretstore

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestBrokerStatusNeedsExplicitCause(t *testing.T) {
	for _, tc := range []struct{ outcome, reason string }{
		{"", "Secret delivery is unavailable."},
		{"sealed", "Secret store is sealed."},
		{"unavailable", "Secret delivery is unavailable."},
		{"private-SENTINEL", "Secret delivery is unavailable."},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			calls := 0
			c, err := New(Connection{URL: "https://broker.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 503, Header: http.Header{"X-Oberth-Secret-Outcome": []string{tc.outcome}, "Retry-After": []string{"1"}}, Body: io.NopCloser(strings.NewReader("private-SENTINEL"))}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_, err = c.JSON(t.Context(), Request{Method: "POST", Path: brokerPath}, nil)
			if calls != 1 || err == nil || publicerr.Classify(err).Reason() != tc.reason || strings.Contains(err.Error(), "SENTINEL") {
				t.Fatal("status or Retry-After invented a broker diagnosis", calls, err)
			}
		})
	}
}
