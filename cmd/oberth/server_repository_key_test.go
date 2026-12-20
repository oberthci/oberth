package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/store/storetest"
	"golang.org/x/crypto/ssh"
)

func repositoryKeyOptions() store.Options {
	return store.DefaultOptions(func() time.Time { return time.Unix(2000000000, 0) })
}

//nolint:gochecknoglobals // Each repository test opens its own copy of the registered fixtures.
var repositoryKeyDatabase = storetest.New(func(t *testing.T, path string) {
	db, err := store.Create(t.Context(), path, repositoryKeyOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	action := stateport.Action{Actor: "operator"}
	if err := db.RegisterUpstream(t.Context(), action, stateport.Upstream{Name: "origin", Org: "team", Kind: "ssh", BaseURL: "ssh://git@forge.oberth.ci/team", KeyName: "dedicated"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"origin/team/one", "origin/team/two"} {
		if _, err := db.RegisterRepository(t.Context(), action, name); err != nil {
			t.Fatal(err)
		}
	}
})

func repositoryKeyFixture(t *testing.T) (serverAdministration, stateport.Repository, stateport.Repository) {
	t.Helper()
	dbpath := repositoryKeyDatabase.Path(t)
	db, err := store.Open(t.Context(), dbpath, repositoryKeyOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	one, err := db.Repository(t.Context(), "origin/team/one", nil)
	if err != nil {
		t.Fatal(err)
	}
	two, err := db.Repository(t.Context(), "origin/team/two", nil)
	if err != nil {
		t.Fatal(err)
	}

	a := serverAdministration{&serverOwners{c: &composition{store: db, config: serverConfig{DatabaseFile: dbpath}}, settings: serverRuntime{DefaultBranch: "refs/heads/main"}}}
	if _, err := a.keyPath("dedicated"); err != nil {
		t.Fatal(err)
	}
	return a, one, two
}

func TestRepositoryDeployKeySelection(t *testing.T) {
	a, one, two := repositoryKeyFixture(t)
	original, err := a.owner.upstream(t.Context(), one.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := changeRepositoryIdentity(t, a, one, "create")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := a.owner.upstream(t.Context(), one.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	configured, err := gitssh.Configure(selected.SSHConfig, gitssh.Config{Host: "forge.oberth.ci"})
	if err != nil || configured.Identity != a.repositoryKeyPath(one.ID) || configured.KnownHosts != a.pinsPath() {
		t.Fatal("repo key or upstream host pins not selected", configured, err)
	}
	if selected.IdentityFingerprint != identity.Fingerprint || original.IdentityFingerprint == selected.IdentityFingerprint {
		t.Fatal("forge evidence did not bind repo key")
	}
	other, err := a.owner.upstream(t.Context(), two.Canonical)
	if err != nil || other.SSHConfig != original.SSHConfig || other.IdentityFingerprint != original.IdentityFingerprint {
		t.Fatal("another repository changed identity", err)
	}
}

func TestRepositoryDeployKeyCreationIsRepeatable(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	first, err := changeRepositoryIdentity(t, a, r, "create")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := changeRepositoryIdentity(t, a, r, "create")
	if err != nil || retry.Fingerprint != first.Fingerprint {
		t.Fatal("rerun replaced the key", err)
	}
}

func TestRepositoryDeployKeyMissingFailsClosed(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a.repositoryKeyPath(r.ID)); err != nil {
		t.Fatal(err)
	}
	assertRepositoryKeyRefused(t, a, r)
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err == nil {
		t.Fatal("repeat creation replaced the missing selected key")
	}
	if _, err := os.Lstat(a.repositoryKeyPath(r.ID)); !os.IsNotExist(err) {
		t.Fatal("read regenerated the selected key", err)
	}
}

func TestRepositoryDeployKeyLegacyAdoptedOnce(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"list", "show", "transport"} {
		t.Run(first, func(t *testing.T) { checkLegacyRepositoryKey(t, first) })
	}
}

func legacyRepositoryKeyFixture(t *testing.T) (serverAdministration, stateport.Repository) {
	t.Helper()
	a, r, _ := repositoryKeyFixture(t)
	path := a.repositoryKeyPath(r.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := generateServerKey(path); err != nil {
		t.Fatal(err)
	}
	return a, r
}

func checkLegacyRepositoryKey(t *testing.T, first string) {
	t.Helper()
	a, r := legacyRepositoryKeyFixture(t)
	path := a.repositoryKeyPath(r.ID)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkLegacyRepositoryKeyRead(t, a, r, first)
	for _, retry := range []string{"list", "show", "transport"} {
		checkLegacyRepositoryKeyRead(t, a, r, retry)
	}
	recorded, err := a.owner.c.store.RepositorySSHKey(t.Context(), r.ID)
	if err != nil || recorded == "" {
		t.Fatal("legacy fingerprint not retained", recorded, err)
	}
	assertRepositoryKeyReceiptAudit(t, a, r, recorded)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("adoption replaced the private key", err)
	}
	if err := generateServerKey(path); err != nil {
		t.Fatal(err)
	}
	assertRepositoryKeyRefused(t, a, r)
	current, err := a.owner.c.store.RepositorySSHKey(t.Context(), r.ID)
	if err != nil || current != recorded {
		t.Fatal("substitution changed the adopted fingerprint", current, err)
	}
}

func checkLegacyRepositoryKeyRead(t *testing.T, a serverAdministration, r stateport.Repository, first string) {
	t.Helper()
	want, err := a.publicIdentityPath(t.Context(), "repository", a.repositoryKeyPath(r.ID))
	if err != nil {
		t.Fatal(err)
	}
	switch first {
	case "list":
		checkRepositoryIdentityList(t, repositoryListService(t, a, nil), r.Canonical, want.Fingerprint)
	case "transport":
		remote, err := a.owner.upstream(t.Context(), r.Canonical)
		if err != nil || remote.IdentityFingerprint != want.Fingerprint {
			t.Fatal("legacy transport key not adopted", remote, err)
		}
	case "show":
		got, err := a.RepositoryIdentity(t.Context(), r, "show")
		if err != nil || got.Source != "repository" || got.Fingerprint != want.Fingerprint {
			t.Fatal("legacy key not adopted", got, err)
		}
	}
}

func TestRepositoryDeployKeyLegacyUnsafeRefused(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"corrupt", "permissions", "directory", "symlink"} {
		t.Run(fault, func(t *testing.T) {
			a, r := legacyRepositoryKeyFixture(t)
			damageRepositoryIdentity(t, a.repositoryKeyPath(r.ID), fault)
			assertRepositoryKeyRefused(t, a, r)
			recorded, err := a.owner.c.store.RepositorySSHKey(t.Context(), r.ID)
			if err != nil || recorded != "" {
				t.Fatal("unsafe legacy key was recorded", recorded, err)
			}
		})
	}
}

func TestRepositoryDeployKeySubstitutionRefused(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err != nil {
		t.Fatal(err)
	}
	if err := generateServerKey(a.repositoryKeyPath(r.ID)); err != nil {
		t.Fatal(err)
	}
	assertRepositoryKeyRefused(t, a, r)
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err == nil {
		t.Fatal("repeat creation accepted a substituted key")
	}
	if _, err := changeRepositoryIdentity(t, a, r, "rotate"); err != nil {
		t.Fatal("explicit rotation could not recover the key", err)
	}
}

func TestRepositoryDeployKeySelectionSurvivesReopen(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	key, err := changeRepositoryIdentity(t, a, r, "create")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.owner.c.store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), a.owner.c.config.DatabaseFile, store.DefaultOptions(func() time.Time { return time.Unix(2000000000, 0) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a.owner.c.store = db
	selected, err := a.owner.upstream(t.Context(), r.Canonical)
	if err != nil || selected.IdentityFingerprint != key.Fingerprint {
		t.Fatal("reopen lost the selected repository key", err)
	}
}

func TestRepositoryDeployKeyLegacyAdoptionSurvivesReopen(t *testing.T) {
	a, r := legacyRepositoryKeyFixture(t)
	key, err := a.RepositoryIdentity(t.Context(), r, "show")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.owner.c.store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), a.owner.c.config.DatabaseFile, store.DefaultOptions(func() time.Time { return time.Unix(2000000000, 0) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a.owner.c.store = db
	for _, retry := range []string{"list", "show", "transport"} {
		checkLegacyRepositoryKeyRead(t, a, r, retry)
	}
	assertRepositoryKeyReceiptAudit(t, a, r, key.Fingerprint)
	remote, err := a.owner.upstream(t.Context(), r.Canonical)
	if err != nil || remote.IdentityFingerprint != key.Fingerprint {
		t.Fatal("reopen lost adopted key", remote, err)
	}
	if err := os.Remove(a.repositoryKeyPath(r.ID)); err != nil {
		t.Fatal(err)
	}
	assertRepositoryKeyRefused(t, a, r)
}

func assertRepositoryKeyRefused(t *testing.T, a serverAdministration, r stateport.Repository) {
	t.Helper()
	for _, operation := range []string{"", "show"} {
		if _, err := a.RepositoryIdentity(t.Context(), r, operation); err == nil {
			t.Errorf("%q accepted inconsistent repository key state", operation)
		}
	}
	if _, err := a.owner.upstream(t.Context(), r.Canonical); err == nil {
		t.Error("forge transport accepted inconsistent repository key state")
	}
}

func TestRepositoryDeployKeyRotation(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	first, err := changeRepositoryIdentity(t, a, r, "create")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := changeRepositoryIdentity(t, a, r, "rotate")
	if err != nil || rotated.Fingerprint == first.Fingerprint {
		t.Fatal("key did not rotate", err)
	}
	after, err := a.owner.upstream(t.Context(), r.Canonical)
	if err != nil || after.IdentityFingerprint != rotated.Fingerprint {
		t.Fatal("rotation was not selected", err)
	}
	shown, err := a.RepositoryIdentity(t.Context(), r, "show")
	if err != nil || shown.Fingerprint != rotated.Fingerprint {
		t.Fatal("show did not retain rotation", err)
	}
}

func TestRepositoryDeployKeyRemoval(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	original, err := a.owner.upstream(t.Context(), r.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err != nil {
		t.Fatal(err)
	}
	removed, err := changeRepositoryIdentity(t, a, r, "remove")
	if err != nil || removed.Source != "upstream" || removed.Fingerprint != original.IdentityFingerprint {
		t.Fatal("removal did not restore upstream identity", err)
	}
	if _, err := os.Lstat(a.repositoryKeyPath(r.ID)); !os.IsNotExist(err) {
		t.Fatal("removed private key remains", err)
	}
}

func TestRepositoryDeployKeyPublicMaterial(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	var diagnostic bytes.Buffer
	a.owner.c.diagnostic = &diagnostic
	identity, err := changeRepositoryIdentity(t, a, r, "create")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(a.repositoryKeyPath(r.ID))
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(identity)
	if bytes.Contains(encoded, raw) || strings.Contains(string(encoded), "PRIVATE KEY") || bytes.Contains(diagnostic.Bytes(), raw) || strings.Contains(diagnostic.String(), "PRIVATE KEY") {
		t.Fatal("response exposed a private key")
	}
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(identity.PublicKey))
	if err != nil || identity.Source != "repository" || identity.Fingerprint != ssh.FingerprintSHA256(public) {
		t.Fatal("incorrect public deploy identity", identity, err)
	}
}

func TestRepositoryDeployKeyPrivateModes(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a.repositoryKeyPath(r.ID), filepath.Dir(a.repositoryKeyPath(r.ID))} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Fatal("repository identity mode is not private", info.Mode())
		}
	}
}

func TestRepositoryDeployKeyReadDoesNotGenerateAndRejectsUnsafeState(t *testing.T) {
	a, one, _ := repositoryKeyFixture(t)
	if _, err := a.RepositoryIdentity(t.Context(), one, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(a.repositoryKeyPath(one.ID))); !os.IsNotExist(err) {
		t.Fatal("reading created repository key state", err)
	}
	if _, err := changeRepositoryIdentity(t, a, one, "create"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(a.repositoryKeyPath(one.ID), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RepositoryIdentity(t.Context(), one, "show"); err == nil {
		t.Fatal("unsafe key permissions were accepted")
	}
	if _, err := a.owner.upstream(t.Context(), one.Canonical); err == nil {
		t.Fatal("unsafe key was used by forge transport")
	}
}

func changeRepositoryIdentity(t *testing.T, a serverAdministration, r stateport.Repository, operation string) (apicontract.RepositoryIdentity, error) {
	t.Helper()
	if err := a.changeRepositoryKey(t.Context(), r, operation); err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	return a.RepositoryIdentity(t.Context(), r, "show")
}

func TestRepositoryDeployKeyGeneratedMode(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "id_ed25519")
	if err := generateServerKey(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("generated private key mode is not 0600", err)
	}
}

func TestRepositoryDeployKeyCannotFollowReregistration(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	if _, err := changeRepositoryIdentity(t, a, r, "create"); err != nil {
		t.Fatal(err)
	}
	action := stateport.Action{Actor: "operator"}
	if err := a.owner.c.store.RemoveRepository(t.Context(), action, r.ID); err != nil {
		t.Fatal(err)
	}
	replacement, err := a.owner.c.store.RegisterRepository(t.Context(), action, r.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := a.RepositoryIdentity(t.Context(), replacement, "")
	if err != nil || identity.Source != "upstream" {
		t.Fatal("replacement registration inherited old private key", err)
	}
	if err := a.changeRepositoryKey(t.Context(), r, "rotate"); err == nil {
		t.Fatal("stale registration changed private key")
	}
}
