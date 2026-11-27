package installer_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestSchema7RollbackReviewRequiresSchema6Recovery(t *testing.T) {
	f, m := maintenanceFixture(t)
	r := installer.Record{Source: installer.Revision{Version: "v0.30.18", Number: 1}, TargetVersion: "v0.30.19", TargetSchema: 7, TargetRevision: 2, Options: m.Options, State: "completed", BackupPath: filepath.Join(f.dir, "pre-upgrade-schema6.age")}
	r.Options.Schema = 6
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.dir, "rollback.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	before := directoryBytes(t, f.dir)
	f.client.ClearActions()
	lines, err := m.RollbackReview()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{"cannot apply this schema transition", "v0.30.18 cannot open schema 7", "matching signed schema-6 release", "schema-6 database-only archive: " + r.BackupPath, "separate empty data volume", "loses all history after the backup", "excludes installation Secrets, store data and logs"} {
		if !strings.Contains(text, want) {
			t.Fatalf("recovery review omits %q: %s", want, text)
		}
	}
	if strings.Contains(text, "Before downgrading") {
		t.Fatal("impossible downgrade still offers ordinary prerequisites")
	}
	if err := m.Rollback(t.Context()); err == nil {
		t.Fatal("cross-schema rollback applied")
	}
	after := directoryBytes(t, f.dir)
	if len(f.client.Actions()) != 0 || len(before) != len(after) {
		t.Fatal("recovery review or refusal changed installation")
	}
	for name, body := range before {
		if string(body) != string(after[name]) {
			t.Fatal("recovery review changed file", name)
		}
	}
}

func TestSchema7UpgradeReviewNamesSchema6Recovery(t *testing.T) {
	f, m := maintenanceFixture(t)
	f.charts.History.Deployed.Version = "v0.30.18"
	f.charts.History.Latest = f.charts.History.Deployed
	setInstalledMetadata(t, f, "v0.30.18", 6)
	m.Options.Schema = 6
	target := loadFixture(t, releaseFor(t, "v0.30.19", 7))
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	text := strings.Join(plan.Plan.Review(), "\n")
	for _, want := range []string{"v0.30.18 cannot open schema 7", "schema-6 database-only archive: " + f.dir + "/backup-", "matching signed schema-6 release", "separate empty data volume", "loses all history after the backup"} {
		if !strings.Contains(text, want) {
			t.Fatalf("upgrade recovery review omits %q: %s", want, text)
		}
	}
}
