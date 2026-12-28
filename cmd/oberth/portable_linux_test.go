package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func portableApp(t *testing.T, f *composedFixture) application {
	t.Helper()
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "test")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(client.Profile{ServerURL: f.config.Public.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "installation.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return application{base: base, env: func(string) string { return "" }, config: client.Config{Now: f.deps.clock.Now, Transport: f.client(f.config.Listen.HTTPS, f.adminCertificate).Transport}}
}

func portableCommand(t *testing.T, app application, args ...string) []byte {
	t.Helper()
	var out, diagnostic bytes.Buffer
	app.out, app.diagnostic = &out, &diagnostic
	app.in = bytes.NewBufferString("test recovery passphrase\n")
	if code := app.run(t.Context(), append(args, "--password-from-stdin")); code != 0 {
		t.Fatal("portable command failed", args, code, diagnostic.String())
	}
	if bytes.Contains(out.Bytes(), []byte("test recovery passphrase")) {
		t.Fatal("password in output")
	}
	return out.Bytes()
}

func TestPortableFreshInstallation(t *testing.T) {
	binary := composeBinary(t)
	path := filepath.Join(t.TempDir(), "copy.age")
	input, batch := composedIssueFile(t)
	if !t.Run("source", func(t *testing.T) {
		f := exportInstallation(t, binary)
		composedIssueCommand(t, f, []string{"issue", "import", input})
		portableCommand(t, portableApp(t, f), "backup", "--profile", "test", "--portable", "--only", "issues", "--out", path)
	}) {
		return
	}
	empty, _, _ := fixture(t, fake.Bindings())
	empty.base = filepath.Join(t.TempDir(), "lost")
	portableCommand(t, empty, "backup", "verify", "--from", path)
	portableCommand(t, empty, "restore", "--from", path, "--dry-run")
	t.Run("fresh", func(t *testing.T) {
		f := exportInstallation(t, binary)
		app := portableApp(t, f)
		for range 2 {
			portableCommand(t, app, "restore", "--profile", "test", "--from", path, "--yes", "--accept-unverified-source")
			for _, want := range batch.Records {
				checkComposedImportedIssue(t, f, want)
			}
		}
	})
}

func portableSecretInstallation(t *testing.T, binary string) (*composedFixture, *storefake.Store) {
	t.Helper()
	f := composeFixture(t, binary)
	backend := f.secretBackend(t)
	f.prepareSecretCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	t.Cleanup(cancel)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	return f, backend
}

func TestPortableWorkflowSecretRecovery(t *testing.T) {
	binary := composeBinary(t)
	path := filepath.Join(t.TempDir(), "work.age")
	var grants []apicontract.AccessAllowArgs
	for i, file := range []string{".oberth/build.yaml", ".oberth/deploy.yaml", ".oberth/build.yaml"} {
		grants = append(grants, apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: file, Step: "build", Secret: []string{"ci/key", "release/key", "default/key"}[i], DefaultBranchOnly: i == 2})
	}
	var expected map[string]string
	if !t.Run("source", func(t *testing.T) {
		f, _ := portableSecretInstallation(t, binary)
		expected = seedPortableSecrets(t, f, grants)
		app := portableApp(t, f)
		token := filepath.Join(app.base, "read-token")
		if err := os.WriteFile(token, []byte("synthetic-session"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Dir(f.config.Files.SecretStoreCA), 0700); err != nil {
			t.Fatal(err)
		}
		config := writeServerConfig(t, f.config)
		portableCommand(t, app, "backup", "--profile", "test", "--only", "secrets", "--out", path, "--store-token-file", token, "--config", config, "--ca-file", f.config.Files.SecretStoreCA)
	}) {
		return
	}
	t.Run("fresh", func(t *testing.T) {
		f, backend := portableSecretInstallation(t, binary)
		remote := f.administratorClient(t)
		for _, q := range grants {
			if err := remote.Invoke(t.Context(), "access_allow", q, &apicontract.Grant{}); err != nil {
				t.Fatal(err)
			}
		}
		portableCommand(t, portableApp(t, f), "restore", "--profile", "test", "--from", path, "--yes", "--accept-unverified-source")
		if len(expected) != 4 {
			t.Fatal("missing account")
		}
		for target, want := range expected {
			if backend.Resources[target]["value"] != want {
				t.Fatal("restored bytes or account scope changed")
			}
		}
	})
}

// Exercise the private HTTP request directly so the CLI preflight cannot
// hide a lost restore precondition in the client or route.
func TestPortableRestoreThroughPrivateRoute(t *testing.T) {
	f, backend := portableSecretInstallation(t, composeBinary(t))
	remote := f.administratorClient(t)
	v := portableTestSecret()
	v.Target.Repo = gittest.Repository
	grant := apicontract.AccessAllowArgs{Repo: v.Target.Repo, Workflow: v.Target.Workflow, Step: v.Target.Step, Secret: v.Target.Secret}
	if err := remote.Invoke(t.Context(), "access_allow", grant, &apicontract.Grant{}); err != nil {
		t.Fatal(err)
	}
	apply := func(scope apicontract.SecretScope, wantSuccess bool) {
		t.Helper()
		ctx := apicontract.WithRestoreScope(t.Context(), scope)
		if _, err := remote.PutSecret(ctx, v.Target, v.Value); (err == nil) != wantSuccess {
			t.Fatal("private route restore precondition", scope, err)
		}
	}
	before := len(backend.Resources)
	apply(apicontract.SecretScope{Tier: "release"}, false)
	apply(apicontract.SecretScope{Tier: "ci", DefaultBranchOnly: true}, false)
	if len(backend.Resources) != before {
		t.Fatal("wrote with incorrect scope")
	}
	apply(v.Scope, true)
	v.Value = []byte("changed")
	apply(v.Scope, false)
	if len(backend.Resources) != before+2 {
		t.Fatal("incorrect account count")
	}
}

func seedPortableSecrets(t *testing.T, f *composedFixture, grants []apicontract.AccessAllowArgs) map[string]string {
	t.Helper()
	expected := map[string]string{}
	remote := f.administratorClient(t)
	for i, q := range grants {
		var grant apicontract.Grant
		if err := remote.Invoke(t.Context(), "access_allow", q, &grant); err != nil {
			t.Fatal(err)
		}
		value := []byte{0, 255, byte(i), 10}
		args := apicontract.SecretPutArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret}
		if _, err := remote.PutSecret(t.Context(), args, value); err != nil {
			t.Fatal(err)
		}
		scope := apicontract.SecretScope{Tier: []string{"ci", "release", "ci"}[i], DefaultBranchOnly: q.DefaultBranchOnly}
		accounts, err := service.SecretAccounts(args, scope)
		if err != nil {
			t.Fatal(err)
		}
		for _, account := range accounts {
			expected["/"+f.config.SecretStore.KVMount+"/steps/"+account+"/"+q.Secret] = base64.StdEncoding.EncodeToString(value)
		}
	}

	return expected
}

func TestPortableInterruptedImportAndLaterConflict(t *testing.T) {
	binary := composeBinary(t)
	a := portableMilestoneParts(t)
	t.Run("interrupted", func(t *testing.T) {
		f := exportInstallation(t, binary)
		remote := f.administratorClient(t)
		if err := importPortableIssues(t.Context(), remote, a.parts[0], false); err != nil {
			t.Fatal(err)
		}
		if err := a.apply(t.Context(), remote); err != nil {
			t.Fatal(err)
		}
		var row model.Issue
		if err := remote.Invoke(t.Context(), "issue_get", apicontract.IssueGetArgs{ID: 2}, &row); err != nil || len(row.Milestones) != 1 || row.Milestones[0] != 1 {
			t.Fatal("resume lost milestone", err)
		}
	})
	t.Run("occupied later part", func(t *testing.T) {
		f := exportInstallation(t, binary)
		remote := f.administratorClient(t)
		b, err := decodeExportFile(a.parts[1])
		if err != nil {
			t.Fatal(err)
		}
		v := b.Records[0]
		v.Milestones = nil
		v.Title = "Different"
		if err := importPortableIssues(t.Context(), remote, portableIssuePart(t, v), false); err != nil {
			t.Fatal(err)
		}
		if err := a.apply(t.Context(), remote); err == nil {
			t.Fatal("overwrote a conflicting part")
		}
		page, err := f.owners.c.store.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Limit: 50, State: "all", Kind: model.IssueMilestone})
		if err != nil || len(page.Issues) != 0 {
			t.Fatal("wrote an earlier part before checking conflicts", err)
		}
		assertLateImportConflict(t, f, remote, a)
	})
}

func assertLateImportConflict(t *testing.T, f *composedFixture, remote *client.Client, a portableArchive) {
	t.Helper()
	// A conflict introduced after preflight must not mask completed parts.
	err := a.importIssueParts(t.Context(), remote)
	if err == nil || !strings.Contains(err.Error(), "part 2 of 2") || strings.Contains(err.Error(), stateport.NoIssuesImported) {
		t.Fatal("missing partial restore outcome", err)
	}
	if _, err = f.owners.c.store.Issue(t.Context(), 1); err != nil {
		t.Fatal("first part should have committed", err)
	}
}

func TestPortableReplayChecksEditedParentsBeforeImport(t *testing.T) {
	f := exportInstallation(t, composeBinary(t))
	ctx := t.Context()
	remote := f.administratorClient(t)
	db := f.owners.c.store
	h := portableTestHeader()
	h.Parts, h.Issues, h.Only = 4, 4, "issues"
	part := func(id int64, parents ...int64) string {
		return portableIssuePart(t, model.IssueImportRecord{ID: id, Upstream: "origin", Title: "Goal", State: model.IssueOpen, CreatedAt: h.Created, Kind: model.IssueMilestone, Author: "source", Milestones: parents})
	}
	a := portableArchive{header: h, parts: []string{part(5), part(4), part(3, 5), part(2, 4)}}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	for _, root := range a.parts[:2] {
		if err := importPortableIssues(ctx, remote, root, false); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(revision int64, parents []int64) {
		t.Helper()
		_, err := db.UpdateIssue(ctx, stateport.Action{Actor: "operator"}, model.IssuePatch{ID: 4, ExpectedRevision: &revision, Milestones: parents})
		if err != nil {
			t.Fatal(err)
		}
	}
	edit(1, []int64{5})
	if err := a.apply(ctx, remote); err == nil || !strings.Contains(err.Error(), "milestone") {
		t.Fatalf("expected destination conflict: %v", err)
	}
	if _, err := db.Issue(ctx, 3); err == nil {
		t.Fatal("committed earlier part before detecting edited destination milestone")
	}
	edit(2, []int64{})
	if err := a.apply(ctx, remote); err != nil {
		t.Fatal(err)
	}
	child, err := db.Issue(ctx, 2)
	if err != nil || len(child.Milestones) != 1 || child.Milestones[0] != 4 {
		t.Fatal("valid replay lost parent", err)
	}
}
