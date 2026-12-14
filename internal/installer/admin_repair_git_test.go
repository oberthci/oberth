package installer_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestAdministratorRepairKeepsUnchangedWorkingGitKey(t *testing.T) {
	t.Parallel()
	f, m := interruptedPreChartRollback(t)
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	checked := false
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase != installer.Installing {
			return nil
		}
		profile := savedRotationProfile(t, f)
		if profile.PreviousAdminKey != profile.AdminKey {
			t.Fatal("repair did not retain the already activated staged key")
		}
		selected, pending, err := f.engine.Credentials.GitAdministrator(f.engine.Now())
		if err != nil || pending || selected.AdminKey != profile.AdminKey {
			t.Fatal("unchanged repair authority became unavailable to Git", err)
		}
		checked = true
		return nil
	})
	if err != nil || !checked {
		t.Fatal("repair did not reach target application", err)
	}
}
