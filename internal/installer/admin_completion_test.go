package installer_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRV1ReadyCompletionFinishesAdministratorHandoff(t *testing.T) {
	t.Parallel()
	for _, schema := range []int{1, 2} {
		t.Run(fmt.Sprintf("schema %d", schema), func(t *testing.T) {
			readyCompletionHandoff(t, schema)
		})
	}
}

func readyCompletionHandoff(t *testing.T, schema int) {
	t.Helper()
	f, m := maintenanceFixture(t)
	first := savedRotationProfile(t, f)
	helperKey, repairs := first.AdminKey, 0
	f.engine.GitHelper = func(_ context.Context, p installer.Profile) ([]string, bool) {
		repairs++
		if readUpgradeRecord(t, f).State != "pending" {
			t.Fatal("upgrade recorded success before helper finalization")
		}
		helperKey = p.AdminKey
		return nil, true
	}
	target := loadFixture(t, releaseFor(t, "v0.30.25", schema))
	interruptUpgradeAtReadiness(t, m, f, target)
	staged := savedRotationProfile(t, f)
	if staged.AdminKey == first.AdminKey || repairs != 0 {
		t.Fatal("fixture did not stop before helper repair")
	}
	result := completeReadyUpgrade(t, m, f, target)
	if repairs != 1 {
		t.Fatal("completed upgrade skipped administrator handoff finalization")
	}
	if result.Profile.AdminKey != staged.AdminKey || result.Profile.AdminCert != staged.AdminCert {
		t.Fatal("completion rotated the current administrator authority")
	}
	if helperKey != result.Profile.AdminKey {
		t.Fatal("completed upgrade leaves Git helper on revoked administrator key")
	}
	if _, err := os.Stat(first.AdminKey); !os.IsNotExist(err) {
		t.Fatal("completed upgrade skipped retirement of old administrator files", err)
	}
}

func completeReadyUpgrade(t *testing.T, m installer.Maintenance, f fixture, target installer.Release) installer.Result {
	t.Helper()
	before, applies, backups := directoryBytes(t, f.dir), len(f.charts.Applies), backupNames(t, f.dir)
	complete, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer complete.Plan.Close()
	if !strings.Contains(strings.Join(complete.Plan.Review(), "\n"), "complete the ready upgrade") {
		t.Fatal("fixture missed completion route")
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) {
		t.Fatal("completion review changed local state")
	}
	result, err := m.Upgrade(t.Context(), complete, complete.Plan.Digest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if readUpgradeRecord(t, f).State != "completed" {
		t.Fatal("completion not recorded")
	}
	if len(f.charts.Applies) != applies || result.BackupPath != "" || result.BackupReminder != "" || !reflect.DeepEqual(backups, backupNames(t, f.dir)) {
		t.Fatal("completion applied a chart or changed backups")
	}
	return result
}

func interruptUpgradeAtReadiness(t *testing.T, m installer.Maintenance, f fixture, target installer.Release) {
	t.Helper()
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Installed {
			return errors.New("interrupted after target readiness")
		}
		return nil
	})
	if err == nil {
		t.Fatal("fixture did not interrupt")
	}
}
