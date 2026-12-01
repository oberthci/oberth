package api_test

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestMCPWebOriginsKeepCertificateRequestsWithoutOrigin(t *testing.T) {
	for _, origins := range [][]string{nil, {"https://direct.example"}, {"https://web.example"}} {
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
			c.BrowserOrigins = []string{"https://direct.example"}
			c.BearerBrowserOrigins = origins
		})
		leaf := &x509.Certificate{NotBefore: f.clock.Now().Add(-time.Hour), NotAfter: f.clock.Now().Add(time.Hour)}
		for _, verified := range []bool{false, true} {
			r := wireRequest("ping", nil)
			r.Header.Del("Authorization")
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
			want := 401
			if verified {
				r.TLS.VerifiedChains = [][]*x509.Certificate{{leaf}}
				want = 200
			}
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			if w.Code != want {
				t.Fatal("missing Origin changed certificate auth", origins, verified, w.Code, w.Body.String())
			}
		}
	}
}

func TestPrimaryBrowserOriginsKeepCertificateSessions(t *testing.T) {
	for _, origin := range []string{"", "https://direct.example"} {
		for _, token := range []string{"", "valid"} {
			f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
				c.BrowserOrigins = []string{"https://direct.example"}
				c.BearerBrowserOrigins = []string{"https://web.example", "https://direct.example"}
			})
			r := wireRequest("tools/call", map[string]any{"name": "run_cancel", "arguments": map[string]any{"id": "11111111"}})
			r.Header.Del("Authorization")
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			r.TLS = reviewCertificate(f)
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			assertSuccess(t, w)
			h := f.bindings.RunCancel.Handler.(*fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt])
			if _, _, calls := h.Observed(); calls != 1 {
				t.Fatal("primary origin changed certificate authority", origin, token, calls)
			}
		}
	}
}

func TestExtraBrowserOriginsRequireBearerAuthorization(t *testing.T) {
	for _, headers := range [][]string{nil, {"Basic valid"}, {"Bearer "}, {"Bearer invalid"}, {"Bearer valid", "Bearer valid"}, {"Bearer valid,invalid"}, {"Bearer valid"}} {
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
			c.BrowserOrigins = []string{"https://direct.example"}
			c.BearerBrowserOrigins = []string{"https://web.example"}
		})
		r := wireRequest("tools/call", map[string]any{"name": "run_cancel", "arguments": map[string]any{"id": "11111111"}})
		r.Header["Authorization"] = headers
		r.Header.Set("Origin", "https://web.example")
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		wantStatus, wantCalls := 401, 0
		if len(headers) == 1 && headers[0] == "Bearer valid" {
			wantStatus, wantCalls = 200, 1
		}
		h := f.bindings.RunCancel.Handler.(*fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt])
		if _, _, calls := h.Observed(); w.Code != wantStatus || calls != wantCalls {
			t.Fatal("extra origin bypassed bearer authentication", headers, w.Code, calls, w.Body.String())
		}
	}
}

func TestPrimaryBrowserOriginsKeepEnrollment(t *testing.T) {
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.BrowserOrigins = []string{"https://direct.example"}
		c.BearerBrowserOrigins = []string{"https://web.example"}
	})
	for _, origin := range []string{"", "https://direct.example"} {
		r := wireRequest("ping", nil)
		r.URL.Path = "/mcp/enroll"
		r.Header.Del("Authorization")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"error":`) {
			t.Fatal("extra origins changed primary enrollment", origin, w.Code, w.Body.String())
		}
	}
}
