package store

import (
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositorySSHKeyPersistsWithRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Create(t.Context(), path, testOptions())
	requireOK(t, err)
	r := atomicRepository(t, s)
	requireOK(t, s.SetRepositorySSHKey(t.Context(), r.ID, "SHA256:repository"))
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	fingerprint, err := s.RepositorySSHKey(t.Context(), r.ID)
	requireOK(t, err)
	if fingerprint != "SHA256:repository" {
		t.Fatal("reopen lost the selected key", fingerprint)
	}
	requireOK(t, s.RemoveRepository(t.Context(), stateport.Action{Actor: "operator"}, r.ID))
	next, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, r.Canonical)
	requireOK(t, err)
	fingerprint, err = s.RepositorySSHKey(t.Context(), next.ID)
	requireOK(t, err)
	if fingerprint != "" {
		t.Fatal("new registration inherited the selected key")
	}
	requireCode(t, s.SetRepositorySSHKey(t.Context(), r.ID, "SHA256:stale"), publicerr.NotFound)
}

func TestRepositorySSHKeyReceiptRollback(t *testing.T) {
	s := testStore(t)
	r := atomicRepository(t, s)
	requireOK(t, s.SetRepositorySSHKey(t.Context(), r.ID, "SHA256:original"))
	execute(t, s.writer, `CREATE TRIGGER refuse_repository_key BEFORE UPDATE OF ssh_key_fingerprint ON repositories BEGIN SELECT RAISE(ABORT,'receipt refused'); END`)
	if err := s.SetRepositorySSHKey(t.Context(), r.ID, "SHA256:replacement"); err == nil {
		t.Fatal("receipt write ignored database failure")
	}
	fingerprint, err := s.RepositorySSHKey(t.Context(), r.ID)
	requireOK(t, err)
	if fingerprint != "SHA256:original" {
		t.Fatal("failed receipt replaced the selected key")
	}
}
