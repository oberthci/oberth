package main

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/store"
	"golang.org/x/crypto/ssh"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRV1AcceptedStagedAuthorityWithExpiredPredecessor(t *testing.T) {
	t.Parallel()
	f, peer := pendingAdministratorFixture(t, store.Schema)
	pending := pendingInstallationProfile(t, f.session.app.base)
	f.session.profile = pending
	previous, err := f.session.engine.Credentials.PreviousAdministrator(f.session.engine.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Model a successful Secret update whose reply/local completion was lost.
	publishAcceptedStagedAdministrator(t, f, pending)
	peer.accept(t, pending)

	// The predecessor expires while the staged certificate remains current.
	expireStagedPredecessor(t, f, previous)

	current, err := f.session.profileClient(pending)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err = current.InstallationState(t.Context()); err != nil {
		t.Fatal("staged identity not accepted", err)
	}
	if _, err = peer.oldClient.InstallationState(t.Context()); err == nil {
		t.Fatal("old authority was not revoked")
	}
	for _, flag := range []string{"--dry-run", "--yes"} {
		app, _, diagnostic := pendingUpgradeApplication(t, f)
		if code := app.run(t.Context(), []string{"upgrade", "--version", "v0.30.25", "--release-dir", f.target, flag}); code != 0 {
			t.Errorf("accepted staged authority blocked by expired predecessor (%s): exit %d: %s", flag, code, diagnostic.String())
		}
	}
}

func publishAcceptedStagedAdministrator(t *testing.T, f signedMaintenance, pending installer.Profile) {
	t.Helper()
	raw, err := os.ReadFile(pending.AdminCert)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := clientcert.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(leaf.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	secrets := f.session.engine.Cluster.Client.CoreV1().Secrets(pending.Namespace)
	secret, err := secrets.Get(t.Context(), "oberth-admin", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secret.Data = map[string][]byte{"admin.pub": ssh.MarshalAuthorizedKey(public), "push.pub": ssh.MarshalAuthorizedKey(public)}
	if _, err = secrets.Update(t.Context(), secret, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func expireStagedPredecessor(t *testing.T, f signedMaintenance, previous installer.Profile) {
	t.Helper()
	raw, err := os.ReadFile(previous.AdminCert)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := clientcert.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	leaf.NotBefore = f.session.engine.Now().Add(-2 * time.Hour)
	leaf.NotAfter = f.session.engine.Now().Add(-time.Hour)
	secrets := f.session.engine.Cluster.Client.CoreV1().Secrets(previous.Namespace)
	ca, err := secrets.Get(t.Context(), "oberth-ca", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(ca.Data["tls.crt"], ca.Data["tls.key"])
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, pair.Leaf, leaf.PublicKey, pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(previous.AdminCert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
}
