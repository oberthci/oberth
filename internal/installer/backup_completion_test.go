package installer_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestCompletedUpgradeReviewBindsSnapshotAccess(t *testing.T) {
	t.Parallel()
	f, m := maintenanceFixture(t)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	record := readUpgradeRecord(t, f)
	if record.State != "completed" || f.charts.History.Deployed.Version != f.release.Version() {
		t.Fatal("fixture did not complete the target upgrade")
	}
	// A lost completion receipt leaves a ready, deployed target to complete.
	record.State = "pending"
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.dir+"/rollback.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	code := 200
	installSnapshotReviewFixture(t, f, &code)
	before, applies := directoryBytes(t, f.dir), len(f.charts.Applies)
	digests := map[string]bool{}
	for _, scenario := range []struct {
		code int
		want string
	}{
		{200, "Full backup: bundled-store snapshot access verified."},
		{403, "Full backup: unavailable; store snapshot access is missing."},
		{503, "Full backup: unverified; store access check failed."},
	} {
		code = scenario.code
		// Keep the planned administrator key fixed; only backup access changes.
		f.engine.Random = bytes.NewReader(bytes.Repeat([]byte{7}, 4096))
		complete, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		digest := assertCompletedBackupReview(t, complete, scenario.want)
		if digests[digest] {
			t.Fatal("completed review digest did not bind changed backup access", code)
		}
		digests[digest] = true
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || len(f.charts.Applies) != applies {
		t.Fatal("completed backup review changed installation state")
	}
}

func assertCompletedBackupReview(t *testing.T, complete *installer.UpgradePlan, want string) string {
	t.Helper()
	defer complete.Plan.Close()
	text := strings.Join(complete.Plan.Review(), "\n")
	if !strings.Contains(text, "Recovery: complete the ready upgrade; no chart or database changes.") {
		t.Fatal("fixture missed the completion route", text)
	}
	if strings.Count(text, "Full backup:") != 1 || !strings.Contains(text, want) || strings.Count(text, installer.BackupLogHint) != 1 {
		t.Fatal("completed upgrade hid or duplicated backup readiness or log coverage", text)
	}
	return complete.Plan.Digest()
}
