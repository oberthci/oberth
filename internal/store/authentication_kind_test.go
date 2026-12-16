package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAuthenticationRetainsPrivateKeyKind(t *testing.T) {
	for i, kind := range []string{"agent", "operator", "installer"} {
		t.Run(kind, func(t *testing.T) {
			s := testStore(t)
			k := stateport.Key{Identity: kind, Fingerprint: "presence-" + kind, Kind: kind, ParkOnPush: kind == "agent", Admin: kind != "agent", Scope: []string{"origin"}}
			action := stateport.Action{Actor: "operator"}
			requireOK(t, s.RegisterKey(t.Context(), action, k))
			digest := strings.Repeat(fmt.Sprint(i+1), 64)
			requireOK(t, s.AddCredential(t.Context(), action, stateport.Credential{Digest: digest, Fingerprint: k.Fingerprint, ExpiresAt: s.options.Clock().Add(time.Hour)}))
			pin := publicPin(t)
			requireOK(t, s.AddCertificatePin(t.Context(), action, stateport.CertificateBinding{Record: testCertificateRecord, Fingerprint: k.Fingerprint, SPKI: pin, ExpiresAt: s.options.Clock().Add(time.Hour)}))
			for _, method := range []string{"bearer", "cert"} {
				var got actor.Actor
				var err error
				if method == "bearer" {
					got, err = s.Authenticate(t.Context(), 0, digest)
				} else {
					got, err = s.AuthenticateCertificate(t.Context(), 0, pin)
				}
				requireOK(t, err)
				want := actor.Actor{Kind: kind, Identity: k.Identity, Fingerprint: k.Fingerprint, Admin: k.Admin, Scope: k.Scope, AuthMethod: method}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: %+v, want %+v", method, got, want)
				}
				raw, err := json.Marshal(got)
				requireOK(t, err)
				if strings.Contains(string(raw), `"kind"`) {
					t.Fatal("private kind leaked", string(raw))
				}
			}
		})
	}
}
