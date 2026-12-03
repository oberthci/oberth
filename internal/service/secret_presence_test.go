package service_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func listSecretPresence(t *testing.T, p *peopleFixture, q apicontract.SecretPutArgs) apicontract.Grant {
	t.Helper()
	call, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: q.Repo})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Grants) != 1 {
		t.Fatal("presence list failed", page, err)
	}
	return page.Grants[0]
}

func TestSecretPresenceDefaultRegrantAndPut(t *testing.T) {
	t.Parallel()
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	approveSecret(t, p, q)
	if _, err := putSecret(t, p, q, []byte("private-presence-before")); err != nil {
		t.Fatal(err)
	}
	if _, err := revokeSecret(t, p, q); err != nil {
		t.Fatal(err)
	}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret, DefaultBranchOnly: true})
	grant, err := execute(t.Context(), call, err)
	account := secretAccountFor(t, q, identityname.StepCIDefault)
	want := []apicontract.Check{{Name: account, State: "absent"}}
	if err != nil || grant.Status != "approved" || !reflect.DeepEqual(grant.Presence, want) {
		t.Fatal("regrant did not report the missing default account", grant, err)
	}
	command := "oberth secret put --repo 'origin/team/widget' --file '.oberth/build.yaml' --step 'build' --default-branch-only 'registry/key' < <value-file>"
	if !strings.Contains(grant.Warning, "Account: "+account) || !strings.Contains(grant.Warning, publicerr.AdministratorLine(command)) {
		t.Fatal("regrant omitted the exact conditioned put command", grant.Warning)
	}
	absent := listSecretPresence(t, p, q)
	if !reflect.DeepEqual(absent.Presence, want) {
		t.Fatal("list did not report absent", absent)
	}
	if _, err := putSecret(t, p, q, []byte("private-presence-after")); err != nil {
		t.Fatal(err)
	}
	present := listSecretPresence(t, p, q)
	want[0].State = "present"
	if !reflect.DeepEqual(present.Presence, want) {
		t.Fatal("put did not become present", present)
	}
	assertPresencePrivate(t, p, f, []any{grant, absent, present})
}

func assertPresencePrivate(t *testing.T, p *peopleFixture, f *revokeStore, output []any) {
	t.Helper()
	rows, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(append(output, rows))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"private-presence-before", "private-presence-after"} {
		assertSecretAbsent(t, raw, []byte(value))
		digest := sha256.Sum256([]byte(value))
		if strings.Contains(string(raw), hex.EncodeToString(digest[:])) {
			t.Fatal("presence exposed a value digest")
		}
	}
	for _, call := range f.backend.Calls {
		if call.Method == "GET" && strings.Contains(call.Path, "/steps/") {
			t.Fatal("administrator presence fetched value bytes")
		}
	}
}

func TestSecretPresenceChecksEveryReadableAccount(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ci", "default", "release"} {
		t.Run(mode, func(t *testing.T) {
			p := people(t)
			f := attachRevokeStore(t, p)
			q := secretTarget()
			kinds := []identityname.Kind{identityname.StepCI, identityname.StepCIDefault}
			switch mode {
			case "release":
				p.f.c.People.ReleaseRoutes = workflowpolicy.ReleaseRoutes{q.Repo: {{Pattern: "v*", File: q.Workflow}}}
				p.f.restart(t)
				kinds = []identityname.Kind{identityname.Step}
			case "default":
				kinds = []identityname.Kind{identityname.StepCIDefault}
			}
			_, err := p.state.ChangeGrant(t.Context(), stateport.Action{Actor: admin().Identity}, stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: q.Repo, File: q.Workflow, Step: q.Step, Path: q.Secret, DefaultBranchOnly: mode == "default"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// An empty value is present; a sibling or a directory is not this key.
			first := secretAccountFor(t, q, kinds[0])
			if err := f.writer.Put(t.Context(), first, q.Secret, nil); err != nil {
				t.Fatal(err)
			}
			want := []apicontract.Check{{Name: first, State: "present"}}
			if len(kinds) > 1 {
				other := secretAccountFor(t, q, kinds[1])
				seedSecret(t, f, other, q.Secret+"/child")
				want = append(want, apicontract.Check{Name: other, State: "absent"})
			}
			if got := listSecretPresence(t, p, q); !reflect.DeepEqual(got.Presence, want) {
				t.Fatal("presence did not follow readable accounts", got, want)
			}
		})
	}
}

func TestSecretPresenceIsAdminOnlyAndUsesLiveAuthority(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"worker", "demoted", "scope narrowed", "materialization"} {
		t.Run(mode, func(t *testing.T) { checkPresenceAuthority(t, mode) })
	}
}

func checkPresenceAuthority(t *testing.T, mode string) {
	t.Helper()
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	approveSecret(t, p, q)
	who := adminCaller()
	if mode == "worker" {
		who = workerCaller()
	}
	call, err := p.f.s.PrepareAccessList(t.Context(), who, apicontract.AccessListArgs{Repo: q.Repo})
	if mode == "materialization" {
		call, err = p.f.s.PrepareAdminAccessList(t.Context(), who, apicontract.AdminAccessListArgs{})
	}
	if err != nil {
		t.Fatal(err)
	}
	a := admin()
	switch mode {
	case "demoted":
		a.Admin = false
		p.f.store.Actors[a.Fingerprint] = a
	case "scope narrowed":
		a.Scope = []string{"other"}
		p.f.store.Actors[a.Fingerprint] = a
	}
	page, err := call(t.Context())
	if mode == "scope narrowed" {
		requireCode(t, err, publicerr.NotFound)
	} else if err != nil || len(page.Grants) != 1 || len(page.Grants[0].Presence) != 0 {
		t.Fatal("presence escaped administrator access list", page, err)
	}
	if len(f.backend.Calls) != 0 {
		t.Fatal("unauthorized presence query contacted store")
	}
}

func TestSecretPresenceFailureDoesNotInventAbsenceOrUndoApproval(t *testing.T) {
	t.Parallel()
	p := people(t)
	f := attachRevokeStore(t, p)
	f.unreachable = true
	q := secretTarget()
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret})
	grant, err := execute(t.Context(), call, err)
	if err != nil || grant.Status != "approved" || len(grant.Presence) != 0 || !strings.Contains(grant.Warning, "Secret presence check failed.") || strings.Contains(grant.Warning, "private-store-response") {
		t.Fatal("saved approval or presence failure was misreported", grant, err)
	}
	list, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: q.Repo})
	page, err := execute(t.Context(), list, err)
	requireCode(t, err, publicerr.Unavailable)
	if len(page.Grants) != 0 || strings.Contains(err.Error(), "private-store-response") {
		t.Fatal("presence failure leaked a partial result or private cause", page, err)
	}
}

func TestSecretPresenceOutputDoesNotDependOnValueBytesOrLength(t *testing.T) {
	t.Parallel()
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	approveSecret(t, p, q)
	var first string
	for _, value := range [][]byte{nil, {0, 1, 255}, []byte(strings.Repeat("private-presence-body", 4096))} {
		if _, err := putSecret(t, p, q, value); err != nil {
			t.Fatal(err)
		}
		grant := listSecretPresence(t, p, q)
		raw, err := json.Marshal(grant)
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = string(raw)
		} else if first != string(raw) {
			t.Fatal("presence output changed with value bytes or length")
		}
	}
	assertPresencePrivate(t, p, f, nil)
}

func TestSecretPresenceApprovalRechecksLiveAdministrator(t *testing.T) {
	t.Parallel()
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret})
	if err != nil {
		t.Fatal(err)
	}
	a := admin()
	a.Admin = false
	p.f.store.Actors[a.Fingerprint] = a
	_, err = call(t.Context())
	requireCode(t, err, publicerr.Forbidden)
	if len(f.backend.Calls) != 0 || len(p.publish.Repositories) != 0 {
		t.Fatal("demoted caller changed a grant or queried presence")
	}
}
