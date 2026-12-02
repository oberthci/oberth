//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/crypto/ssh"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryDeployKeyAdapterLifecycle(t *testing.T) {
	a, r, _ := repositoryKeyFixture(t)
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cache, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(root, "git"), Scratch: filepath.Join(root, "scratch"), Binary: binary})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	}()
	a.owner.cache = cache
	key, err := a.RepositoryIdentity(t.Context(), r, "create")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := a.RepositoryIdentity(t.Context(), r, "rotate")
	if err != nil || key.Fingerprint == rotated.Fingerprint {
		t.Fatal("adapter did not rotate", err)
	}
	restored, err := a.RepositoryIdentity(t.Context(), r, "remove")
	if err != nil || restored.Source != "upstream" {
		t.Fatal("adapter did not remove", err)
	}
	if _, err := a.RepositoryIdentity(t.Context(), r, "create"); err != nil {
		t.Fatal(err)
	}
	if err := (serverPeopleStore{Store: a.owner.c.store, owner: a.owner}).RemoveRepository(t.Context(), stateport.Action{Actor: "operator"}, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RepositoryIdentity(t.Context(), r, "rotate"); err == nil {
		t.Fatal("removed registration regained a key")
	}
}

func TestRepositoryDeployKeyRealForgeDenialKeepsKeyPrivate(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	a := serverAdministration{f.owners}
	r, err := f.owners.c.store.Repository(t.Context(), gittest.Repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := a.RepositoryIdentity(t.Context(), r, "create")
	if err != nil {
		t.Fatal(err)
	}
	var offered atomic.Pointer[string]
	denied := *f.forge.config.Load()
	denied.NoClientAuth = false
	denied.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		fingerprint := ssh.FingerprintSHA256(key)
		offered.Store(&fingerprint)
		return nil, errors.New("identity refused")
	}
	f.forge.config.Store(&denied)
	problem := publicerr.Classify(a.ProbeRepository(t.Context(), r))
	if offered.Load() == nil || *offered.Load() != identity.Fingerprint {
		t.Fatal("forge did not receive repository key")
	}
	if problem == nil || problem.Reason() != gitport.ForgeDeniedReason || !strings.Contains(strings.Join(problem.Context, " "), identity.Fingerprint) {
		t.Fatal("forge denial lost reason or public fingerprint", problem)
	}
	raw, err := os.ReadFile(a.repositoryKeyPath(r.ID))
	if err != nil {
		t.Fatal(err)
	}
	response, _ := json.Marshal(identity)
	observed := string(response) + problem.Error() + f.trace.String()
	if strings.Contains(observed, string(raw)) || strings.Contains(observed, "PRIVATE KEY") {
		t.Fatal("private deploy key entered response or logs")
	}
}
