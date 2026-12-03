package service_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestSourcePinAccessPersistsAuditsAndRevokes(t *testing.T) {
	p := people(t)
	administrator, pin := sourcePinAdministrator(t, p)
	q := apicontract.AccessAllowArgs{Kind: "source-pin", Repo: repository, Producer: "origin/team/source", Reason: "read source"}
	keysBefore, err := p.state.Keys(t.Context(), store.KeyFilter{Page: store.Page{Limit: 200}})
	if err != nil || len(keysBefore) != 1 {
		t.Fatal("fixture has no installed administrator keys", err)
	}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), administrator, q)
	grant, err := execute(t.Context(), call, err)
	if err != nil || grant.Status != "approved" || grant.Path != q.Producer || grant.Repo != q.Repo {
		t.Fatal("source pin not approved", grant, err)
	}
	revoke, err := p.f.s.PrepareAccessRevoke(t.Context(), administrator, apicontract.AccessRevokeArgs{Kind: q.Kind, Repo: q.Repo, Producer: q.Producer, Reason: "stop source"})
	receipt, err := execute(t.Context(), revoke, err)
	if err != nil || receipt.State != "revoked" {
		t.Fatal("source pin not revoked", receipt, err)
	}
	assertSourcePinRecords(t, p, q, administrator.Actor.Identity)
	keysAfter, err := p.state.Keys(t.Context(), store.KeyFilter{Page: store.Page{Limit: 200}})
	if err != nil || !reflect.DeepEqual(keysBefore, keysAfter) {
		t.Fatal("source policy rotated keys", err)
	}
	installedActor(t, p, pin)
	assertSourcePinReopen(t, p, q)
}

func TestSourcePinAccessRequiresCurrentAdministratorAndExactArguments(t *testing.T) {
	p := people(t)
	q := apicontract.AccessAllowArgs{Kind: "source-pin", Repo: repository, Producer: "origin/team/source"}
	if _, err := p.f.s.PrepareAccessAllow(t.Context(), workerCaller(), q); err == nil {
		t.Fatal("worker allowed source pin")
	}
	if _, err := p.f.s.PrepareAccessRevoke(t.Context(), workerCaller(), apicontract.AccessRevokeArgs{Kind: q.Kind, Repo: q.Repo, Producer: q.Producer}); err == nil {
		t.Fatal("worker revoked source pin")
	}
	for _, producer := range []string{"", "source", "*", "origin/team/../source", "origin/team/source=other"} {
		bad := q
		bad.Producer = producer
		if _, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), bad); err == nil {
			t.Fatal("inexact producer accepted", producer)
		}
	}
	for _, mutate := range []func(*apicontract.AccessAllowArgs){func(q *apicontract.AccessAllowArgs) { q.Step = "build" }, func(q *apicontract.AccessAllowArgs) { q.DefaultBranchOnly = true }, func(q *apicontract.AccessAllowArgs) { q.Workflow = ".oberth/build.yaml" }} {
		bad := q
		mutate(&bad)
		if _, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), bad); err == nil {
			t.Fatal("unrelated source pin selector accepted", bad)
		}
	}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	live := adminCaller().Actor
	live.Admin = false
	p.f.store.Actors[live.Fingerprint] = live
	_, err = call(t.Context())
	requireCode(t, err, publicerr.Forbidden)
	snapshot, err := p.state.Grants(t.Context(), nil)
	if err != nil || len(snapshot.Grants) != 0 {
		t.Fatal("stale administrator changed policy", snapshot, err)
	}
}

func assertSourcePinRecords(t *testing.T, p *peopleFixture, q apicontract.AccessAllowArgs, identity string) {
	t.Helper()
	list, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Kind: q.Kind, Repo: q.Repo, Revoked: true})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Grants) != 1 || page.Grants[0].Status != "revoked" || page.Grants[0].Path != q.Producer {
		t.Fatal("revoked source pin missing from list", page, err)
	}
	assertSourcePinAudit(t, p, q, identity)
}

func assertSourcePinAudit(t *testing.T, p *peopleFixture, q apicontract.AccessAllowArgs, identity string) {
	t.Helper()
	audits, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "authority.changed", Limit: 20})
	if err != nil || len(audits) != 2 {
		t.Fatal("source changes were not audited", audits, err)
	}
	seen := map[bool]string{}
	for _, audit := range audits {
		var details struct {
			Grant  stateport.GrantChange `json:"grant"`
			Reason string                `json:"reason"`
		}
		if err := json.Unmarshal([]byte(audit.Details), &details); err != nil {
			t.Fatal(err)
		}
		if audit.Actor != identity || details.Grant.Kind != stateport.GrantSourcePin || details.Grant.Repository != q.Repo || details.Grant.Path != q.Producer {
			t.Fatal("audit lost source pin identity", audit)
		}
		seen[details.Grant.Revoke] = details.Reason
	}
	if seen[false] != q.Reason || seen[true] != "stop source" {
		t.Fatal("audit lost grant/revoke reasons", seen)
	}
}

func assertSourcePinReopen(t *testing.T, p *peopleFixture, q apicontract.AccessAllowArgs) {
	t.Helper()
	reopened, err := store.Open(t.Context(), p.path, store.DefaultOptions(p.f.c.Now))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snapshot, err := reopened.Grants(t.Context(), []string{q.Repo})
	if err != nil || len(snapshot.Grants) != 1 || !snapshot.Grants[0].Revoke || snapshot.Grants[0].Path != q.Producer {
		t.Fatal("reopen lost revoked pin", snapshot, err)
	}
}

func sourcePinAdministrator(t *testing.T, p *peopleFixture) (apicontract.Caller, string) {
	t.Helper()
	certificateKey, pin := installCertificate(t, p)
	_, push := publicKeys(t)
	if err := p.f.s.InstallAdmin(t.Context(), certificateKey, []byte(push)); err != nil {
		t.Fatal(err)
	}
	who := installedActor(t, p, pin)
	p.f.store.Actors[who.Fingerprint] = who
	return apicontract.Caller{Actor: who}, pin
}
