package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryKeyActionsAreAdminOnlyAndAuditBeforeStorage(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"show", "rotate", "remove", "create"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			checkRepositoryKeyAuthority(t, operation)
		})
	}
}

func checkRepositoryKeyAuthority(t *testing.T, operation string) {
	t.Helper()
	p := people(t)
	count := 0
	p.f.c.People.Administration.(*testAdministration).RepositoryKey = func(ctx context.Context, r stateport.Repository, op string) (apicontract.RepositoryIdentity, error) {
		records, err := p.state.AdministrativeAudit(ctx, nil, stateport.AdministrativeFilter{Action: "repository.key." + op, Limit: 10})
		if err != nil || len(records) != 1 || records[0].ResourceID != repository || records[0].Actor != admin().Identity || op != operation {
			t.Fatal("key action preceded audit", records, err)
		}
		count++
		return apicontract.RepositoryIdentity{Source: "repository", Fingerprint: "SHA256:public", PublicKey: "ssh-ed25519 public"}, nil
	}
	p.f.restart(t)

	if err := invokeRepositoryKey(t, p, operation, workerCaller()); err == nil || count != 0 {
		t.Fatal("non-admin key action was accepted", err)
	}
	scoped := adminCaller()
	scoped.Actor.Scope = []string{"origin"}
	p.f.store.Actors[scoped.Actor.Fingerprint] = scoped.Actor
	if err := invokeRepositoryKey(t, p, operation, scoped); err == nil || count != 0 {
		t.Fatal("scoped admin key action was accepted", err)
	}
	p.f.store.Actors[admin().Fingerprint] = admin()
	if err := invokeRepositoryKey(t, p, operation, adminCaller()); err != nil || count != 1 {
		t.Fatal("admin key action failed", count, err)
	}
}

func TestRepositoryKeyAuditFailurePreventsStorage(t *testing.T) {
	p := people(t)
	p.admin.Fail = errors.New("audit unavailable")
	p.f.c.People.Admin = p.admin
	p.f.c.People.Administration.(*testAdministration).RepositoryKey = func(context.Context, stateport.Repository, string) (apicontract.RepositoryIdentity, error) {
		t.Fatal("key changed without audit")
		return apicontract.RepositoryIdentity{}, nil
	}
	p.f.restart(t)
	call, err := p.f.s.PrepareRepoKeyRotate(t.Context(), adminCaller(), apicontract.RepoKeyRotateArgs{Repo: repository})
	if _, err := execute(t.Context(), call, err); err == nil {
		t.Fatal("audit failure was ignored")
	}
}

func TestRepositoryListPublishesOnlyIdentityFingerprint(t *testing.T) {
	p := people(t)
	p.f.c.People.Administration.(*testAdministration).RepositoryKey = func(_ context.Context, r stateport.Repository, op string) (apicontract.RepositoryIdentity, error) {
		if op != "" || r.Canonical != repository {
			t.Fatal("list mutated or selected another repository", r, op)
		}
		return apicontract.RepositoryIdentity{Source: "repository", Fingerprint: "SHA256:public", PublicKey: "ssh-ed25519 public", Remedy: "private administrative guidance"}, nil
	}
	p.f.restart(t)
	call, err := p.f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{})
	out, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if !strings.Contains(string(raw), `"fingerprint":"SHA256:public"`) || strings.Contains(string(raw), "public_key") || strings.Contains(string(raw), "remedy") {
		t.Fatal("repository list did not expose only fingerprint", string(raw))
	}
}

func TestRepositoryListPublishesSafeIdentityRefusal(t *testing.T) {
	p := people(t)
	p.f.c.People.Administration.(*testAdministration).RepositoryKey = func(context.Context, stateport.Repository, string) (apicontract.RepositoryIdentity, error) {
		return apicontract.RepositoryIdentity{Source: "repository", Fingerprint: "SHA256:unverified", PublicKey: "private payload", Remedy: "private path"}, errors.New("private cause and path")
	}
	p.f.restart(t)
	call, err := p.f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{RecentRuns: true})
	out, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"display_reason":"SSH identity refused."`) || !strings.Contains(text, `"remedy":`) || strings.Contains(text, "private") || strings.Contains(text, "unverified") || strings.Contains(text, "public_key") {
		t.Fatal("repository list lost safe refusal or exposed identity failure details", text)
	}
}

func TestRepositoryKeyRechecksCurrentAdminBeforeAudit(t *testing.T) {
	p := people(t)
	writes := 0
	p.f.c.People.Administration.(*testAdministration).RepositoryKey = func(context.Context, stateport.Repository, string) (apicontract.RepositoryIdentity, error) {
		writes++
		return apicontract.RepositoryIdentity{}, nil
	}
	p.f.restart(t)
	call, err := p.f.s.PrepareRepoKeyRotate(t.Context(), adminCaller(), apicontract.RepoKeyRotateArgs{Repo: repository})
	if err != nil {
		t.Fatal(err)
	}
	actor := admin()
	actor.Admin = false
	p.f.store.Actors[actor.Fingerprint] = actor
	if _, err := call(t.Context()); err == nil || writes != 0 {
		t.Fatal("revoked admin changed repository key", err)
	}
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "repository.key.rotate", Limit: 10})
	if err != nil || len(rows) != 0 {
		t.Fatal("revoked admin wrote audit", rows, err)
	}
}

func invokeRepositoryKey(t *testing.T, p *peopleFixture, operation string, c apicontract.Caller) error {
	t.Helper()
	if operation == "create" {
		call, err := p.f.s.PrepareRepoAdd(t.Context(), c, apicontract.RepoAddArgs{Repo: repository, Upstream: "origin", DedicatedKey: true})
		_, err = execute(t.Context(), call, err)
		return err
	}
	var call apicontract.Call[apicontract.RepositoryIdentity]
	var err error
	q := apicontract.RepoKeyShowArgs{Repo: repository}
	switch operation {
	case "show":
		call, err = p.f.s.PrepareRepoKeyShow(t.Context(), c, q)
	case "rotate":
		call, err = p.f.s.PrepareRepoKeyRotate(t.Context(), c, apicontract.RepoKeyRotateArgs(q))
	case "remove":
		call, err = p.f.s.PrepareRepoKeyRemove(t.Context(), c, apicontract.RepoKeyRemoveArgs(q))
	}
	_, err = execute(t.Context(), call, err)
	return err
}
