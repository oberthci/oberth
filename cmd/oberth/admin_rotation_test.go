package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/crypto/ssh"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type rotationAuth struct {
	storeAuth
	denied atomic.Bool
	roots  *x509.CertPool
	now    time.Time
}

func (a *rotationAuth) Certificate(ctx context.Context, cert *x509.Certificate) (apicontract.Caller, error) {
	if a.denied.Load() {
		return apicontract.Caller{}, publicerr.New(publicerr.Forbidden, "Identity was revoked.", "Use a current identity.", nil)
	}
	return a.storeAuth.Certificate(ctx, cert)
}

func rotationAuthority(t *testing.T, f signedMaintenance) *rotationAuth {
	t.Helper()
	server := composeFixture(t, composeBinary(t))
	server.prepareAdministrator(t)
	close(server.allowList)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, server.config, server.deps, server.trace) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("rotation server did not join")
		}
	})
	startup, stopStartup := serverStartupContext(t)
	defer stopStartup()
	started := time.Now() //nolint:forbidigo // Readiness diagnostics measure the test's wall-clock wait.
	select {
	case <-server.trace.ready:
	case err := <-done:
		t.Fatalf("rotation server failed after %s: %v; %s", time.Since(started), err, server.trace.String()) //nolint:forbidigo // Elapsed wall time diagnoses loaded hosts.
	case <-startup.Done():
		t.Fatalf("rotation server not ready after %s: %v; %s", time.Since(started), startup.Err(), server.trace.String()) //nolint:forbidigo // Elapsed wall time diagnoses loaded hosts.
	}
	auth := &rotationAuth{storeAuth: storeAuth{db: server.owners.c.store}}
	raw, err := os.ReadFile(f.session.profile.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := clientcert.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	auth.roots, auth.now = x509.NewCertPool(), f.session.engine.Now()
	auth.roots.AddCert(ca)
	register := func(ctx context.Context, profile installer.Profile) error {
		published := rotationProfile(t, f)
		if published.AdminKey != profile.AdminKey || published.AdminCert != profile.AdminCert {
			t.Fatal("server authority changed before the profile was published")
		}
		secret, err := f.session.engine.Cluster.Client.CoreV1().Secrets(profile.Namespace).Get(ctx, "oberth-admin", meta.GetOptions{})
		if err != nil {
			return err
		}
		return server.owners.service.InstallAdmin(ctx, secret.Data["admin.pub"], secret.Data["push.pub"])
	}
	f.session.engine.CheckEndpoint = register
	if err := register(t.Context(), f.session.profile); err != nil {
		t.Fatal(err)
	}
	return auth
}

func rotationProfile(t *testing.T, f signedMaintenance) installer.Profile {
	t.Helper()
	p, err := readInstallationProfile(filepath.Join(f.session.app.base, "installed"), false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func rotationCertificate(t *testing.T, p installer.Profile) *x509.Certificate {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(p.AdminCert, p.AdminKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestCopiedAdministratorCertificateIsRevokedAcrossRotationAndRollback(t *testing.T) {
	f := signedMaintenanceFixture(t)
	auth := rotationAuthority(t, f)
	old := rotationCertificate(t, f.session.profile)
	if _, err := auth.Certificate(t.Context(), old); err != nil {
		t.Fatal("initial administrator refused", err)
	}
	upgradeSignedFixture(t, &f)
	current := rotationCertificate(t, rotationProfile(t, f))
	assertRotationAuthority(t, auth, old, current)
	assertRotationAudit(t, auth, old, current)
	app, out, diagnostic := f.rollbackApplication(t)
	if code := app.run(t.Context(), []string{"rollback", "--release-dir", f.previous, "--yes"}); code != 0 {
		t.Fatal("rollback failed", out, diagnostic)
	}
	if got := rotationCertificate(t, rotationProfile(t, f)); !got.Equal(current) {
		t.Fatal("rollback changed the profile certificate")
	}
	assertRotationAuthority(t, auth, old, current)
	public, err := ssh.NewPublicKey(current.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%x", sha256.Sum256(ssh.MarshalAuthorizedKey(public)))
	if f.charts.Applies[len(f.charts.Applies)-1].Values["adminPublicKeySHA256"] != want {
		t.Fatal("rollback rollout checksum does not name current administrator authority")
	}
}

func assertRotationAuthority(t *testing.T, auth *rotationAuth, old, current *x509.Certificate) {
	t.Helper()
	if string(old.RawSubjectPublicKeyInfo) == string(current.RawSubjectPublicKeyInfo) {
		t.Fatal("rotation reused the administrator SPKI")
	}
	// The copied leaf still passes CA validation; only current server authority
	// may decide revocation, independently of deleting local credential files.
	if _, err := old.Verify(x509.VerifyOptions{Roots: auth.roots, CurrentTime: auth.now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatal("copied certificate expired instead of being revoked", err)
	}
	if _, err := auth.Certificate(t.Context(), old); publicerr.Classify(err).Code() != publicerr.Forbidden {
		t.Fatal("copied old administrator certificate still authenticates", err)
	}
	caller, err := auth.Certificate(t.Context(), current)
	if err != nil || !caller.Actor.Admin || caller.Actor.Identity != "install-admin" {
		t.Fatal("profile-held replacement refused", err)
	}
	pub, err := ssh.NewPublicKey(old.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.db.Key(t.Context(), ssh.FingerprintSHA256(pub))
	if err != nil || !key.Revoked {
		t.Fatal("old push authority survived rotation", err)
	}
}

func assertRotationAudit(t *testing.T, auth *rotationAuth, old, current *x509.Certificate) {
	t.Helper()
	pub, _ := ssh.NewPublicKey(old.PublicKey)
	next, _ := ssh.NewPublicKey(current.PublicKey)
	rows, _, err := auth.db.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var detail struct {
			Previous string `json:"previous_fingerprint"`
		}
		if row.Action == "identity.install" && json.Unmarshal([]byte(row.Details), &detail) == nil && detail.Previous == ssh.FingerprintSHA256(pub) && strings.Contains(row.Details, ssh.FingerprintSHA256(next)) {
			return
		}
	}
	t.Fatal("rotation lacks an audit binding old and new authority")
}
