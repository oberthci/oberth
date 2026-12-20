package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"golang.org/x/crypto/ssh"
)

func TestSSHIdentityPreservesRevocationForRefusalLogs(t *testing.T) {
	db, err := openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(func() time.Time { return time.Unix(100, 0) }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	owner := &serverOwners{c: &composition{store: db}}
	key := observationSigner(t).PublicKey()
	_, err = owner.sshIdentity(t.Context(), key)
	var missing *sshserver.UnregisteredError
	if !errors.As(err, &missing) || missing.Revoked {
		t.Fatal("unknown key was not classified as unregistered", err)
	}
	action := stateport.Action{Actor: "operator"}
	fingerprint := ssh.FingerprintSHA256(key)
	if err := db.RegisterKey(t.Context(), action, stateport.Key{Identity: "agent", Fingerprint: fingerprint, Kind: "agent", ParkOnPush: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.sshIdentity(t.Context(), key); err != nil {
		t.Fatal("registered key refused", err)
	}
	if err := db.RevokeKey(t.Context(), action, fingerprint); err != nil {
		t.Fatal(err)
	}
	_, err = owner.sshIdentity(t.Context(), key)
	if !errors.As(err, &missing) || !missing.Revoked {
		t.Fatal("revoked key was not classified as revoked", err)
	}
}
