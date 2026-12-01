package api_test

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestReviewExtraOriginsKeepAdminAuthority(t *testing.T) {
	for _, configured := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			token string
			admin bool
			want  int
		}{{"absent", "", false, 401}, {"invalid", "invalid", false, 401}, {"ordinary bearer", "valid", false, 403}, {"admin bearer", "valid", true, 200}} {
			f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
				c.BrowserOrigins = []string{"https://direct.example"}
				if configured {
					c.BearerBrowserOrigins = []string{"https://web.example"}
				}
			})
			caller := admin()
			caller.Actor.Admin = tc.admin
			f.auth.Set(caller, nil)
			r := httptest.NewRequest("POST", "/api/admin/version", bytes.NewBufferString("{}"))
			r.Header.Set("Origin", "https://web.example")
			r.Header.Set("Content-Type", "application/json")
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			t.Logf("configured=%v auth=%s admin HTTP=%d", configured, tc.name, w.Code)
			if w.Code != tc.want || tc.want == 200 && strings.Contains(w.Body.String(), `"error"`) {
				t.Errorf("admin authority changed: got HTTP %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		}
	}
}

func TestReviewExtraOriginDoesNotAuthorizeCertificateSession(t *testing.T) {
	for _, configured := range []bool{false, true} {
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
			c.BrowserOrigins = []string{"https://direct.example"}
			if configured {
				c.BearerBrowserOrigins = []string{"https://web.example"}
			}
		})
		for _, path := range []string{"/mcp", "/api/events/wait"} {
			for _, token := range []string{"", "valid", "invalid"} {
				r := wireRequest("tools/call", map[string]any{"name": "run_cancel", "arguments": map[string]any{"id": "11111111"}})
				r.URL.Path = path
				r.Header.Del("Authorization")
				if token != "" {
					r.Header.Set("Authorization", "Bearer "+token)
				}
				r.Header.Set("Origin", "https://web.example")
				r.TLS = reviewCertificate(f)
				w := httptest.NewRecorder()
				f.server.Handler().ServeHTTP(w, r)
				h := f.bindings.RunCancel.Handler.(*fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt])
				_, _, calls := h.Observed()
				t.Logf("configured=%v path=%s bearer=%q HTTP=%d mutation-calls=%d", configured, path, token, w.Code, calls)
				if w.Code != 403 || calls != 0 {
					t.Errorf("extra browser origin authorized a certificate session: %s", w.Body.String())
				}
			}
		}
	}
}

func TestReviewExtraOriginDoesNotWidenEnrollment(t *testing.T) {
	for _, configured := range []bool{false, true} {
		h := &fake.Handler[model.InviteRedemption, model.InviteCertificate]{}
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
			c.BrowserOrigins = []string{"https://direct.example"}
			c.Enroll = h
			if configured {
				c.BearerBrowserOrigins = []string{"https://web.example"}
			}
		})
		for _, token := range []string{"", "valid", "invalid"} {
			r := wireRequest("tools/call", map[string]any{"name": "uplink_redeem", "arguments": model.InviteRedemption{
				Secret: "fixture-invite", CSR: "fixture-csr", CAPin: "fixture-pin", ServerURL: "https://direct.example", SSHPublicKey: "fixture-ssh-key",
			}})
			r.URL.Path = "/mcp/enroll"
			r.Header.Del("Authorization")
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			r.Header.Set("Origin", "https://web.example")
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			_, _, calls := h.Observed()
			t.Logf("configured=%v bearer=%q enrollment: HTTP=%d redeem-calls=%d", configured, token, w.Code, calls)
			if w.Code != 403 || calls != 0 {
				t.Errorf("extra browser origin expanded the unauthenticated enrollment surface: %s", w.Body.String())
			}
		}
	}
}

func reviewCertificate(f *fixture) *tls.ConnectionState {
	leaf := &x509.Certificate{NotBefore: f.clock.Now().Add(-time.Hour), NotAfter: f.clock.Now().Add(time.Hour)}
	return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
}
