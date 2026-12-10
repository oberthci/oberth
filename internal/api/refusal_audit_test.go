package api

import (
	"net/http/httptest"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestUnavailableStatusAloneDoesNotPromiseRetry(t *testing.T) {
	s := &Server{config: Config{Classify: publicerr.Classify}}
	for _, tc := range []struct {
		reason string
		retry  string
	}{
		{"Secret store is sealed.", ""},
		{"Native API access denied", ""},
		{"A required service is unavailable.", ""},
		{messages()["authbusy"].reason, "1"},
		{messages()["restarting"].reason, "1"},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/status", nil)
		s.writeError(w, r, publicerr.New(publicerr.Unavailable, tc.reason, "Restore the service before repeating the operation.", nil), 0)
		if w.Code != 503 || w.Header().Get("Retry-After") != tc.retry {
			t.Fatalf("%s: status=%d retry=%q", tc.reason, w.Code, w.Header().Get("Retry-After"))
		}
	}
}
