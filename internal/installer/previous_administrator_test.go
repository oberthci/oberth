package installer_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestPreviousAdministratorIsConfinedVerifiedAndReadOnly(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"", "completed", "expired", "missing", "foreign-path"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			previousAdministratorCase(t, failure)
		})
	}
}

func previousAdministratorCase(t *testing.T, failure string) {
	t.Helper()
	f := setup(t)
	first := apply(t, f, prepare(t, f)).Profile
	if failure == "completed" {
		assertPreviousAdministrator(t, f, installer.Profile{}, f.engine.Now())
		return
	}
	f.client.PrependReactor("update", "secrets", func(a ktest.Action) (bool, runtime.Object, error) {
		if a.(ktest.UpdateAction).GetObject().(*core.Secret).Name == "oberth-admin" {
			return true, nil, errors.New("publication interrupted")
		}
		return false, nil, nil
	})
	p := prepare(t, f)
	if _, err := f.engine.Apply(t.Context(), p, p.Digest(), nil); err == nil {
		t.Fatal("fixture did not stop at administrator publication")
	}
	now := changePreviousAdministrator(t, f, first, failure)
	if failure != "" {
		first = installer.Profile{}
	}
	assertPreviousAdministrator(t, f, first, now)
}

func changePreviousAdministrator(t *testing.T, f fixture, first installer.Profile, failure string) time.Time {
	t.Helper()
	now := f.engine.Now()
	switch failure {
	case "expired":
		now = now.AddDate(2, 0, 0)
	case "missing":
		if err := os.Remove(first.AdminCert); err != nil {
			t.Fatal(err)
		}
	case "foreign-path":
		profile := savedRotationProfile(t, f)
		profile.PreviousAdminKey = filepath.Join(filepath.Dir(f.dir), "outside.key")
		if err := os.WriteFile(filepath.Join(f.dir, "installation.json"), []byte(jsonOf(t, profile)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return now
}

func assertPreviousAdministrator(t *testing.T, f fixture, want installer.Profile, now time.Time) {
	t.Helper()
	before := directoryBytes(t, f.dir)
	f.client.ClearActions()
	previous, err := f.engine.Credentials.PreviousAdministrator(now)
	if want.AdminKey == "" {
		if err == nil {
			t.Fatal("invalid retained administrator accepted")
		}
	} else if err != nil || previous.AdminKey != want.AdminKey || previous.AdminCert != want.AdminCert {
		t.Fatal("retained administrator pair not recovered", err)
	}
	if before["installation.json"] != directoryBytes(t, f.dir)["installation.json"] || len(f.client.Actions()) != 0 {
		t.Fatal("source identity lookup changed the handoff")
	}
}
