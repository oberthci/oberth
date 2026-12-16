//go:build linux

// These tests exercise the Linux server and Git receive path.

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"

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
	refuseForeignRenewal(t, f, filepath.Dir(f.identity))
	renewInstalledClient(t, f, filepath.Dir(f.identity))
	renewed := f.joinedCertificate(t).Leaf
	if !renewed.NotAfter.After(first.NotAfter) || renewed.NotAfter.Sub(renewed.NotBefore) != first.NotAfter.Sub(first.NotBefore) {
		t.Fatal("renewal did not extend expiry by the joined lifetime", first.NotBefore, first.NotAfter, renewed.NotBefore, renewed.NotAfter)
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

// refuseForeignRenewal asks the server, over the lane's own certificate, to certify another key.
func refuseForeignRenewal(t *testing.T, f *composedFixture, dir string) {
	t.Helper()
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(other)
	if err != nil {
		t.Fatal(err)
	}
	csr, err := client.RenewalCSR(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	var renewed apicontract.Identity
	err = f.profileClient(t, dir).Invoke(t.Context(), "client_renew", apicontract.ClientRenewArgs{CSR: string(csr)}, &renewed)
	if err == nil || !strings.Contains(err.Error(), "Renewal must keep the current key.") || renewed.Certificate != "" {
		t.Fatal("server certified another key for the lane", err)
	}
}
