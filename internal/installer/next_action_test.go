package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
)

// A new installation's next action asks for the forge's own SSH URL and names
// no one user or path shape.
func TestFirstInstallNamesTheAcceptedForgeURL(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := apply(t, f, prepare(t, f))
	if r.Next != installer.FirstRunNext || !strings.Contains(r.Next, "own SSH user and path, run oberth repo add <forge-url>.") || strings.Contains(r.Next, "git@") {
		t.Fatal("first run hides the forge URL shape", r.Next)
	}
	if len(r.Next) > 120 {
		t.Fatal("next action exceeds the remedy bound", len(r.Next))
	}
}

// A fresh install whose server never became ready leaves a deployed release;
// its retry is still the first run and names the first-run step.
func TestRetriedFreshInstallIsStillTheFirstRun(t *testing.T) {
	t.Parallel()
	synctest.Test(t, retriedFreshInstallIsStillTheFirstRun)
}

func retriedFreshInstallIsStillTheFirstRun(t *testing.T) {
	t.Helper()
	f := setup(t)
	f.engine.Timeout = 50 * time.Millisecond
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return errors.New("server not ready") }
	p := prepare(t, f)
	if _, err := f.engine.Apply(t.Context(), p, p.Digest(), nil); err == nil {
		t.Fatal("fixture: an unready server completed the install")
	}
	if f.charts.History.Deployed.Number == 0 {
		t.Fatal("fixture: the failed install left no deployed release")
	}
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	retry := apply(t, f, prepare(t, f))
	if retry.Updated || retry.Next != installer.FirstRunNext {
		t.Fatal("retried fresh install claimed an update", retry.Updated, retry.Next)
	}
	if again := apply(t, f, prepare(t, f)); !again.Updated || again.Next != installer.UpdateNext {
		t.Fatal("apply after a completed install is not an update", again.Updated, again.Next)
	}
}

// A partial abandoned key file cannot block publication of a fresh generation;
// the selected owner's complete key still proves update authority.
func TestPartialAdministratorKeyFileIsReplaced(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := apply(t, f, prepare(t, f))
	key, err := os.ReadFile(first.Profile.AdminKey)
	if err != nil {
		t.Fatal(err)
	}
	earlier := filepath.Join(f.dir, "admin-"+strings.Repeat("e", 64)+".key")
	if err = os.WriteFile(earlier, key, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(first.Profile.AdminKey, key[:len(key)/2], 0600); err != nil {
		t.Fatal(err)
	}
	profile := first.Profile
	profile.AdminKey = earlier
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.dir, "installation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	second := apply(t, f, prepare(t, f))
	if _, err := os.Stat(second.Profile.AdminKey); err != nil || second.Profile.AdminKey == first.Profile.AdminKey {
		t.Fatal("partial file prevented fresh key publication", err)
	}
	if _, err := os.Stat(first.Profile.AdminKey); !os.IsNotExist(err) {
		t.Fatal("partial abandoned file was retained", err)
	}
}

// An update keeps the deploy key, repositories and identities: it prints no
// first-run step, and the rotated administrator key has its own file.
func TestUpdateKeepsTheFirstRunAndRotatesAdministratorKeyFile(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := apply(t, f, prepare(t, f))
	second := apply(t, f, prepare(t, f))
	if first.Updated || !second.Updated || second.Next != installer.UpdateNext || len(second.Next) > 120 {
		t.Fatal("update repeated the first run", first.Updated, second.Updated, second.Next)
	}
	if second.Profile.AdminKey == first.Profile.AdminKey {
		t.Fatal("rotation reused the old administrator key file")
	}
	if _, err := os.Stat(second.Profile.AdminKey); err != nil {
		t.Fatal("reused administrator key file lost", err)
	}
}
