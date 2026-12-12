package api_test

import (
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http/httptest"
	"testing"
)

type webWire struct {
	Path, Method, Body string
	Headers            map[string]string
	Refusal            struct {
		Reason, Remedy string
		Status         int
	}
}

func TestMCPOriginCannotFollowUntrustedHost(t *testing.T) {
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.BrowserOrigins = []string{"https://oberth.ci/mcp"}
		c.BearerBrowserOrigins = []string{"https://web.example:9443"}
	})
	for _, origin := range []string{"null", "", "https://evil.example", "https://oberth.ci.evil.example", "https://web.example.evil:9443", "https://web.example:9444", "http://web.example:9443"} {
		t.Run(origin, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/mcp", nil)
			r.Host = "evil.example"
			r.Body = unreadBody{t}
			r.Header.Set("Origin", origin)
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatal("untrusted origin reached the body", origin, w.Code)
			}
		})
	}
}
