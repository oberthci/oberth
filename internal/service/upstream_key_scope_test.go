package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestSharedKeyImportKeepsAdminAndPrivateAuditBoundary(t *testing.T) {
	p := people(t)
	request := apicontract.UpstreamProvideKeyArgs{Name: "origin", Shared: true, PrivateKey: "private-key-audit-marker"}
	effects := 0
	p.f.c.People.Administration = &testAdministration{Key: func(_ context.Context, q apicontract.UpstreamProvideKeyArgs) (apicontract.UpstreamKeyResult, error) {
		effects++
		if q != request {
			t.Fatal("shared identity confirmation changed before persistence")
		}
		return apicontract.UpstreamKeyResult{Scope: "shared identity replaced; affects: origin"}, nil
	}}
	p.f.restart(t)
	scoped := adminCaller()
	scoped.Actor.Identity, scoped.Actor.Fingerprint = "scoped-admin", "scoped-admin"
	scoped.Actor.Scope = []string{"origin"}
	p.f.store.Actors[scoped.Actor.Fingerprint] = scoped.Actor
	for _, who := range []apicontract.Caller{workerCaller(), scoped} {
		call, err := p.f.s.PrepareUpstreamProvideKey(t.Context(), who, request)
		if _, err = execute(t.Context(), call, err); err == nil || effects != 0 {
			t.Fatal("non-administrator changed a shared key")
		}
	}
	call, err := p.f.s.PrepareUpstreamProvideKey(t.Context(), adminCaller(), request)
	if _, err = execute(t.Context(), call, err); err != nil || effects != 1 {
		t.Fatal("administrator key import failed", err)
	}
	records, _, err := p.state.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, record := range records {
		if strings.Contains(record.Details, request.PrivateKey) {
			t.Fatal("private key entered the audit")
		}
		found = found || record.Action == "upstream.provide_key"
	}
	if !found {
		t.Fatal("key import was not audited")
	}
}
