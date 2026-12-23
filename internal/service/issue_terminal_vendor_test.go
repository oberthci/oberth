package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestIssueLockTransportVendorDisplay(t *testing.T) {
	for _, vendor := range []string{"", "cli", "chatgpt", "claude", "gemini", "other"} {
		name := vendor
		if name == "" {
			name = "unset"
		}
		t.Run(name, func(t *testing.T) {
			p := people(t)
			v := createTask(t, p, "origin", "Transport display")
			c := workerCaller()
			c.AgentVendor = vendor
			call, err := p.f.s.PrepareIssueLock(t.Context(), c, apicontract.IssueLockArgs{ID: v.ID})
			lock, err := execute(t.Context(), call, err)
			want := vendor
			if vendor == "cli" {
				want = ""
			}
			if err != nil || lock.Vendor != want {
				t.Fatalf("transport %q: vendor=%q, want %q; %v", vendor, lock.Vendor, want, err)
			}
		})
	}
}

func TestIssueLockExplicitCLIVendorStillRefused(t *testing.T) {
	p := people(t)
	v := createTask(t, p, "origin", "Explicit display")
	c := workerCaller()
	c.AgentVendor = "cli"
	_, err := p.f.s.PrepareIssueLock(t.Context(), c, apicontract.IssueLockArgs{ID: v.ID, Vendor: "cli"})
	requireCode(t, err, publicerr.InvalidInput)
}
