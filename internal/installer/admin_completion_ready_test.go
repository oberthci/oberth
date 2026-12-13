package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/installer"
	"os"
	"path/filepath"
	"testing"
)

func TestRVCompletionMarksRecoveredInstallationReady(t *testing.T) {
	f, m := maintenanceFixture(t)
	p := savedRotationProfile(t, f)
	p.Ready = false // A first apply was interrupted after its server became ready.
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.dir, "installation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	target := loadFixture(t, releaseFor(t, "v0.30.25", 1))
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Installed {
			return context.Canceled
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("interruption missing", err)
	}
	result := completeReadyUpgrade(t, m, f, target)
	if !result.Profile.Ready || !savedRotationProfile(t, f).Ready {
		t.Fatal("completed recovery left Ready=false; later applies incorrectly repeat first-install guidance")
	}
}
