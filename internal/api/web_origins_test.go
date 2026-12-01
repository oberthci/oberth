package api_test

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestMCPWebOriginsKeepCertificateRequestsWithoutOrigin(t *testing.T) {
	for _, origins := range [][]string{nil, {"https://direct.example"}, {"https://direct.example", "https://web.example"}} {
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.BrowserOrigins = origins })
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
