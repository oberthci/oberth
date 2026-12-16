//go:build linux

// These tests exercise the Linux server and Git receive path.

package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/reponame"
	"golang.org/x/crypto/ssh"
)

// A ":push" lane renews itself over its own certificate; the renewal keeps its exact scope.
func TestComposedInvitedUplinkExpiresOverSSHAndRenewalExtendsIt(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.deps.clock.Now = f.clock.Now
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	scope := []string{reponame.PushOnlyScope, gittest.Repository}
	f.enrollScoped(t, scope)
	key := readSSHSigner(t, f.identity)
	// A stale credential clock must not expire the real SSH transport.
	f.clock.Advance(-time.Minute)
	f.assertSSHAuthentication(t, []ssh.Signer{key}, true)
	f.clock.Advance(time.Minute)
	first := f.joinedCertificate(t).Leaf
	uplink, err := f.owners.c.store.Key(t.Context(), ssh.FingerprintSHA256(key.PublicKey()))
	if err != nil || !uplink.ExpiresAt.Equal(first.NotAfter) {
		t.Fatal("joined uplink did not persist its certificate lifetime", err)
	}
	f.clock.Advance(time.Hour)
	renewInstalledClient(t, f, filepath.Dir(f.identity))
	renewed := f.joinedCertificate(t).Leaf
	if !renewed.NotAfter.After(first.NotAfter) {
		t.Fatal("renewal did not extend expiry")
	}
	uplink, err = f.owners.c.store.Key(t.Context(), uplink.Fingerprint)
	if err != nil || uplink.Admin || uplink.Revoked || !slices.Equal(uplink.Scope, scope) || !uplink.ExpiresAt.Equal(renewed.NotAfter) {
		t.Fatal("push-only renewal changed the stored identity", uplink, err)
	}
	f.clock.Advance(first.NotAfter.Sub(f.clock.Now()))
	f.assertSSHAuthentication(t, []ssh.Signer{key}, true)
	f.clock.Advance(renewed.NotAfter.Sub(f.clock.Now()))
	f.assertSSHAuthentication(t, []ssh.Signer{key}, false)
}
