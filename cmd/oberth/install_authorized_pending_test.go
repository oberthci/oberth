package main

import (
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/store"
)

// A lost publication reply can leave the local profile pending even though
// the running server has already switched to the staged administrator.
func TestRV1AuthorizedPendingUpgradeWithoutPredecessorCertificate(t *testing.T) {
	t.Parallel()
	f, peer := pendingAdministratorFixture(t, store.Schema)
	pending := pendingInstallationProfile(t, f.session.app.base)
	f.session.profile = pending
	previous, err := f.session.engine.Credentials.PreviousAdministrator(f.session.engine.Now())
	if err != nil {
		t.Fatal(err)
	}
	peer.accept(t, pending)
	current, err := f.session.profileClient(pending)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err = current.InstallationState(t.Context()); err != nil {
		t.Fatal("fixture staged authority is not accepted", err)
	}
	if err = os.Remove(previous.AdminCert); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--dry-run", "--yes"} {
		app, _, diagnostic := pendingUpgradeApplication(t, f)
		if code := app.run(t.Context(), []string{"upgrade", "--version", "v0.30.25", "--release-dir", f.target, flag}); code != 0 {
			t.Fatalf("accepted staged authority still requires an unused predecessor certificate (%s): exit %d: %s", flag, code, diagnostic.String())
		}
	}
}
