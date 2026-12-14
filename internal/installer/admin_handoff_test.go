package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestAdministratorRotationReviewProtectsMatchingBackups(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := apply(t, f, prepare(t, f))
	plan := prepare(t, f)
	text := strings.Join(plan.Review(), "\n")
	for _, required := range []string{
		"Current administrator key: " + first.Profile.AdminKey,
		"Keep each backup's matching admin key offline; rotation prunes local old keys.",
	} {
		if !strings.Contains(text, required) {
			t.Fatal("rotation review omits existing backup recovery", required)
		}
	}
	for _, line := range plan.Review() {
		if strings.HasPrefix(line, "Keep each backup") && len(line) > 80 {
			t.Fatal("backup reminder exceeds 80 columns", line)
		}
	}
}

// Every apply rotates administrator authority; choice-isolation checks still
// compare all other server fields. Rotation has its own deciding checksum test.
func withoutAdministratorRollout(o map[string]any) {
	if o["kind"] == "Deployment" && o["metadata"].(map[string]any)["name"] == "oberth" {
		template := o["spec"].(map[string]any)["template"].(map[string]any)
		delete(template["metadata"].(map[string]any)["annotations"].(map[string]any), "checksum/admin")
	}
}

func savedRotationProfile(t *testing.T, f fixture) installer.Profile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "installation.json"))
	if err != nil {
		t.Fatal(err)
	}
	var profile installer.Profile
	if err = json.Unmarshal(raw, &profile); err != nil {
		t.Fatal(err)
	}
	return profile
}

func TestAdministratorHandoffPublishesBeforeSecretAndPrunesAfterReadiness(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := apply(t, f, prepare(t, f))
	f.client.PrependReactor("update", "secrets", func(a ktest.Action) (bool, runtime.Object, error) {
		secret := a.(ktest.UpdateAction).GetObject().(*core.Secret)
		if secret.Name == "oberth-admin" {
			profile := savedRotationProfile(t, f)
			if !profile.BootstrapPending || profile.PreviousAdminKey != first.Profile.AdminKey || profile.AdminKey == first.Profile.AdminKey {
				t.Fatal("new credentials were not published before authority replacement")
			}
			if _, err := os.Stat(profile.AdminCert); err != nil {
				t.Fatal("published certificate missing", err)
			}
		}
		return false, nil, nil
	})
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error {
		if _, err := os.Stat(first.Profile.AdminCert); err != nil {
			t.Fatal("old certificate removed before replacement readiness", err)
		}
		return nil
	}
	second := apply(t, f, prepare(t, f))
	if second.Profile.BootstrapPending || second.Profile.PreviousAdminKey != "" {
		t.Fatal("completed profile retained pending authority")
	}
	if _, err := os.Stat(first.Profile.AdminKey); !os.IsNotExist(err) {
		t.Fatal("completed rotation retained old private key", err)
	}
}

func TestAdministratorHandoffResumesFailedSecretPublication(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := apply(t, f, prepare(t, f))
	fail := true
	f.client.PrependReactor("update", "secrets", func(a ktest.Action) (bool, runtime.Object, error) {
		if fail && a.(ktest.UpdateAction).GetObject().(*core.Secret).Name == "oberth-admin" {
			return true, nil, errors.New("publication interrupted")
		}
		return false, nil, nil
	})
	plan := prepare(t, f)
	if _, err := f.engine.Apply(t.Context(), plan, plan.Digest(), nil); err == nil {
		t.Fatal("failed publication reported success")
	}
	pending := savedRotationProfile(t, f)
	if !pending.BootstrapPending || pending.PreviousAdminKey != first.Profile.AdminKey {
		t.Fatal("interruption lost the owner proof")
	}
	fail = false
	second := apply(t, f, prepare(t, f))
	if second.Profile.AdminKey != pending.AdminKey {
		t.Fatal("retry discarded the staged replacement")
	}
}

func TestAdministratorHandoffRefusesStaleReviewBeforeWrites(t *testing.T) {
	t.Parallel()
	f := setup(t)
	apply(t, f, prepare(t, f))
	stale := prepare(t, f)
	current := prepare(t, f)
	apply(t, f, current)
	before := directoryBytes(t, f.dir)
	f.client.ClearActions()
	if _, err := f.engine.Apply(t.Context(), stale, stale.Digest(), nil); err == nil {
		t.Fatal("stale rotation replaced current credentials")
	}
	if before["installation.json"] != directoryBytes(t, f.dir)["installation.json"] {
		t.Fatal("stale review changed the profile")
	}
	for _, action := range f.client.Actions() {
		if !readOnly(action) {
			t.Fatal("stale rotation wrote cluster state")
		}
	}
}

func TestAdministratorHandoffRefusesConcurrentSecretReplacement(t *testing.T) {
	t.Parallel()
	f := setup(t)
	apply(t, f, prepare(t, f))
	plan := prepare(t, f)
	_, err := f.engine.Apply(t.Context(), plan, plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Saving {
			secret, err := f.client.CoreV1().Secrets("oberth").Get(t.Context(), "oberth-admin", meta.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			secret.Data["admin.pub"] = []byte("concurrent replacement")
			_, err = f.client.CoreV1().Secrets("oberth").Update(t.Context(), secret, meta.UpdateOptions{})
			if err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})
	if err == nil {
		t.Fatal("rotation overwrote a concurrent owner")
	}
	secret, err := f.client.CoreV1().Secrets("oberth").Get(t.Context(), "oberth-admin", meta.GetOptions{})
	if err != nil || string(secret.Data["admin.pub"]) != "concurrent replacement" {
		t.Fatal("concurrent replacement was overwritten", err)
	}
}

func TestAdministratorHandoffRefusesProfileChangeWithUnchangedHistory(t *testing.T) {
	t.Parallel()
	f := setup(t)
	apply(t, f, prepare(t, f))
	plan := prepare(t, f)
	profile := savedRotationProfile(t, f)
	profile.AdminCert = filepath.Join(f.dir, "other.crt")
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.dir, "installation.json")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	f.client.ClearActions()
	if _, err = f.engine.Apply(t.Context(), plan, plan.Digest(), nil); err == nil {
		t.Fatal("changed profile accepted under stale review")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(raw) {
		t.Fatal("stale review overwrote the profile", err)
	}
	for _, action := range f.client.Actions() {
		if !readOnly(action) {
			t.Fatal("stale profile review caused cluster writes")
		}
	}
}

func TestAdministratorHandoffRejectsUnconfinedOrCompletedOwnerProof(t *testing.T) {
	t.Parallel()
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "completed", true: "unconfined"}[pending], func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			first := apply(t, f, prepare(t, f))
			profile := first.Profile
			profile.BootstrapPending = pending
			profile.PreviousAdminKey = profile.AdminKey
			if pending {
				profile.PreviousAdminKey = filepath.Join(filepath.Dir(f.dir), "outside.key")
			}
			raw, err := json.Marshal(profile)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(f.dir, "installation.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			f.client.ClearActions()
			if plan, err := f.engine.Prepare(t.Context(), f.release, f.choices); err == nil {
				plan.Close()
				t.Fatal("invalid previous-owner proof accepted")
			}
			for _, action := range f.client.Actions() {
				if !readOnly(action) {
					t.Fatal("invalid proof caused cluster writes")
				}
			}
		})
	}
}
