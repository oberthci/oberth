package service_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func seedInvalidGrant(t *testing.T, p *peopleFixture) apicontract.Grant {
	t.Helper()
	q := secretTarget()
	g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: q.Repo, File: q.Workflow, Path: "registry/it's-key", DefaultBranchOnly: true}
	if _, err := p.state.ChangeGrant(t.Context(), stateport.Action{Actor: admin().Identity}, g, nil); err != nil {
		t.Fatal(err)
	}
	return listSecretPresence(t, p, q)
}

func TestRevokeIDRemovesInvalidSavedGrantExactly(t *testing.T) {
	p := people(t)
	f := attachRevokeStore(t, p)
	grant := seedInvalidGrant(t, p)
	q := secretTarget()
	if _, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Secret: grant.Path}); err == nil {
		t.Fatal("new grant accepted an empty step")
	}
	call, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), apicontract.AccessRevokeArgs{Repo: grant.Repo, GrantID: grant.ID})
	receipt, err := execute(t.Context(), call, err)
	if err != nil || receipt.ID != grant.ID || receipt.State != "revoked" {
		t.Fatal(receipt, err)
	}
	assertInvalidGrantRevoked(t, p, f, grant)
}

func assertInvalidGrantRevoked(t *testing.T, p *peopleFixture, f *revokeStore, grant apicontract.Grant) {
	t.Helper()
	snapshot, err := p.state.Grants(t.Context(), []string{grant.Repo})
	if err != nil || len(snapshot.Grants) != 1 {
		t.Fatal(snapshot, err)
	}
	saved := snapshot.Grants[0]
	want := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: grant.Repo, File: grant.File, Path: grant.Path, DefaultBranchOnly: true, Revoke: true, Capability: json.RawMessage("null")}
	if !reflect.DeepEqual(saved, want) || len(f.backend.Calls) != 0 {
		t.Fatal("revocation changed saved selectors or queried an invalid account", saved, f.backend.Calls)
	}
	if len(p.publish.Repositories) != 1 || p.publish.Repositories[0] != grant.Repo {
		t.Fatal("revocation was not published")
	}
	pageCall, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: grant.Repo})
	page, err := execute(t.Context(), pageCall, err)
	if err != nil || len(page.Grants) != 0 {
		t.Fatal("invalid grant remains active", page, err)
	}
}

func TestRevokeIDRequiresSavedScopedGrantAndAdministrator(t *testing.T) {
	p := people(t)
	grant := seedInvalidGrant(t, p)
	for _, q := range []apicontract.AccessRevokeArgs{
		{Repo: grant.Repo, GrantID: grant.ID + "missing"},
		{Repo: grant.Repo, GrantID: grant.ID, Step: "other"},
		{Repo: grant.Repo, GrantID: grant.ID, Kind: "store_path"},
		{Repo: grant.Repo, GrantID: strings.Replace(grant.ID, grant.Repo, "origin/team/other", 1)},
	} {
		if _, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), q); err == nil {
			t.Fatal("unchecked ID revoke", q)
		}
	}
	q := apicontract.AccessRevokeArgs{Repo: grant.Repo, GrantID: grant.ID}
	_, err := p.f.s.PrepareAccessRevoke(t.Context(), workerCaller(), q)
	requireCode(t, err, publicerr.Forbidden)
	call, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), q)
	if err != nil {
		t.Fatal(err)
	}
	live := admin()
	live.Admin = false
	p.f.store.Actors[live.Fingerprint] = live
	_, err = call(t.Context())
	requireCode(t, err, publicerr.Forbidden)
	if len(p.publish.Repositories) != 0 {
		t.Fatal("demoted administrator revoked a grant")
	}
}

func TestRevokeIDRetainsStoredSecretDeletionAndRetry(t *testing.T) {
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	approveSecret(t, p, q)
	grant := listSecretPresence(t, p, q)
	f.unreachable = true
	args := apicontract.AccessRevokeArgs{Repo: q.Repo, GrantID: grant.ID}
	call, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), args)
	receipt, err := execute(t.Context(), call, err)
	if err == nil || receipt.State != "revoked" {
		t.Fatal(receipt, err)
	}
	assertGrantState(t, p, q, true)
	wantCommand := "oberth access revoke --repo 'origin/team/widget' --workflow '.oberth/build.yaml' --step 'build' --secret 'registry/key'"
	if publicerr.Classify(err).Command() != wantCommand {
		t.Fatal("secret deletion retry is not executable", err)
	}
	f.unreachable = false
	call, err = p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), args)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	if deleteCalls(f) != 3 {
		t.Fatal("ID revocation skipped account deletion", deleteCalls(f))
	}
}
