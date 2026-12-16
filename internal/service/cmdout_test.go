package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCMDOUTUplinkListReportsExpiry(t *testing.T) {
	p := people(t)
	expiry := p.f.c.Now().Add(2 * time.Hour)
	for _, key := range []stateport.Key{{Kind: "agent", ParkOnPush: true, Identity: "dated", Fingerprint: "dated-key", ExpiresAt: expiry}, {Kind: "agent", ParkOnPush: true, Identity: "permanent", Fingerprint: "permanent-key"}} {
		if err := p.state.RegisterKey(t.Context(), stateport.Action{Actor: admin().Identity}, key); err != nil {
			t.Fatal(err)
		}
	}
	call, err := p.f.s.PrepareUplinkList(t.Context(), adminCaller(), apicontract.UplinkListArgs{})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Uplinks) != 2 {
		t.Fatal(err, page)
	}
	byName := map[string]apicontract.Uplink{}
	for _, row := range page.Uplinks {
		byName[row.Identity] = row
	}
	dated, permanent := byName["dated"], byName["permanent"]
	if dated.NoExpiry || dated.ExpiresAt == nil || !dated.ExpiresAt.Equal(expiry) {
		t.Fatal("lost expiry", dated)
	}
	if !permanent.NoExpiry || permanent.ExpiresAt != nil {
		t.Fatal("invented expiry", permanent)
	}

}

func assertCMDOUTIssuedExpiry(t *testing.T, issued apicontract.Identity, want time.Time) {
	t.Helper()
	raw, err := json.Marshal(issued)
	var result struct {
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err != nil || json.Unmarshal(raw, &result) != nil || result.ExpiresAt == nil || !result.ExpiresAt.Equal(want) {
		t.Fatal("response omitted persisted expiry")
	}
}

func TestCMDOUTOtherIdentityResponsesRemainUnchanged(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"certificate", "renew", "scope", "rotate"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			checkCMDOUTOtherIdentityResponse(t, command)
		})
	}
}

func checkCMDOUTOtherIdentityResponse(t *testing.T, command string) {
	t.Helper()
	p := people(t)
	registered := registerReviewKey(t, p, "registered")
	csr, _ := publicKeys(t)
	var call apicontract.Call[apicontract.Identity]
	var err error
	switch command {
	case "certificate":
		call, err = p.f.s.PrepareUplinkCert(t.Context(), adminCaller(), apicontract.UplinkCertArgs{Identity: registered.Identity, Fingerprint: registered.Fingerprint, CSR: csr})
	case "renew":
		issue, issueErr := p.f.s.PrepareUplinkCert(t.Context(), adminCaller(), apicontract.UplinkCertArgs{Identity: registered.Identity, Fingerprint: registered.Fingerprint, CSR: csr})
		issued, issueErr := execute(t.Context(), issue, issueErr)
		if issueErr != nil {
			t.Fatal(issueErr)
		}
		who := admin()
		who.Identity, who.Fingerprint, who.AuthMethod, who.Admin = registered.Identity, registered.Fingerprint, "cert", false
		p.f.store.Actors[registered.Fingerprint] = who
		call, err = p.f.s.PrepareClientRenew(t.Context(), certificateCaller(t, who, issued.Certificate), apicontract.ClientRenewArgs{CSR: csr})
	case "scope":
		all := "*"
		scope := []*string{&all}
		call, err = p.f.s.PrepareUplinkScope(t.Context(), adminCaller(), apicontract.UplinkScopeArgs{Identity: registered.Identity, Fingerprint: registered.Fingerprint, Scope: &scope})
	case "rotate":
		replacement := registerReviewKey(t, p, registered.Identity)
		call, err = p.f.s.PrepareUplinkRotate(t.Context(), adminCaller(), apicontract.UplinkRotateArgs{Identity: registered.Identity, Fingerprint: registered.Fingerprint, ReplacementFingerprint: replacement.Fingerprint})
	}
	result, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	var fields map[string]any
	if err != nil || json.Unmarshal(raw, &fields) != nil {
		t.Fatal("invalid identity result")
	}
	if _, present := fields["expires_at"]; present {
		t.Fatal("other identity response acquired an expiry")
	}
}
