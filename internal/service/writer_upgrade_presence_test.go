package service_test

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/secretstore"
)

func TestWriterPolicyUpgradeRestoresAdministratorAccessListPresence(t *testing.T) {
	t.Parallel()
	p := people(t)
	f := attachRevokeStore(t, p)
	client, cfg := f.writer.Client, f.writer.Config
	if err := client.Setup(t.Context(), []byte("operator"), cfg); err != nil {
		t.Fatal(err)
	}
	q := secretTarget()
	approveSecret(t, p, q)
	if _, err := putSecret(t, p, q, []byte("private-upgrade-value")); err != nil {
		t.Fatal(err)
	}
	f.backend.Resources["/sys/policies/acl/oberth-writer"]["policy"] = `path "oberth/steps/*" { capabilities = ["create", "update", "delete"] }
path "auth/token/revoke-self" { capabilities = ["update"] }`
	// This boundary enforces the changed capability so the old policy reproduces
	// the live store's refusal instead of the permissive fake's successful LIST.
	guarded, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: writerPolicyTransport(f)})
	if err != nil {
		t.Fatal(err)
	}
	defer guarded.Close()
	if err = guarded.Readiness(t.Context()); err != nil {
		t.Fatal("old writer policy changed store health", err)
	}
	f.writer.Client = guarded
	p.f.c.People.SecretWriter = f.writer
	p.f.restart(t)
	list, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: q.Repo})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Grants) != 1 || page.Grants[0].Presence[0].State != "unknown" {
		t.Fatal("previous policy did not reproduce unknown presence", page, err)
	}
	if err = client.Check(t.Context(), []byte("operator"), cfg); err == nil {
		t.Fatal("previous policy unexpectedly passed check")
	}
	if err = client.UpgradeWriterPolicy(t.Context(), secretstore.BackupAuthorization{Config: cfg, Share: []byte("private-share"), Receipt: filepath.Join(t.TempDir(), "pending.json")}); err != nil {
		t.Fatal(err)
	}
	checkReconciledPresence(t, p, f)
}

func checkReconciledPresence(t *testing.T, p *peopleFixture, f *revokeStore) {
	t.Helper()
	if err := f.writer.Client.Check(t.Context(), []byte("operator"), f.writer.Config); err != nil {
		t.Fatal("reconciled policy failed check", err)
	}
	q := secretTarget()
	grant := listSecretPresence(t, p, q)
	if len(grant.Presence) != 2 || grant.Presence[0].State != "present" || grant.Presence[1].State != "present" {
		t.Fatal("administrator access list did not show presence", grant.Presence)
	}
}

func writerPolicyTransport(f *revokeStore) reviewAddressTransport {
	return func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/sys/health" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"initialized":true,"sealed":false}`))}, nil
		}
		if r.Method == "LIST" && !strings.Contains(f.backend.Resources["/sys/policies/acl/oberth-writer"]["policy"].(string), `"list"`) {
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(`{"errors":["permission denied"]}`))}, nil
		}
		return f.RoundTrip(r)
	}
}
