package service_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestBrowserUplinkEnrollmentPolicy(t *testing.T) {
	for _, admin := range []bool{false, true} {
		t.Run(fmt.Sprint("admin=", admin), func(t *testing.T) {
			p := people(t)
			call, err := p.f.s.PrepareUplinkAdd(t.Context(), adminCaller(), apicontract.UplinkAddArgs{
				Identity: "browser-reader", Scope: []string{"*"}, Admin: admin,
				BearerDigest: digestText("fixture browser credential"), TTL: "2h",
			})
			issued, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			key, err := p.state.Key(t.Context(), issued.Fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(key.Fingerprint, "bearer:") || key.Kind != "agent" || !key.ParkOnPush || key.Admin != admin {
				t.Fatal("browser registration lost its authoritative binding")
			}
		})
	}
}
