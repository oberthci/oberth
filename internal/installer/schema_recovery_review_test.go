package installer_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestSchema11RollbackReviewRequiresSchema10Recovery(t *testing.T) {
	f, m := maintenanceFixture(t)
	r := installer.Record{Source: installer.Revision{Version: "v0.30.23-rc3", Number: 1}, TargetVersion: "v0.30.23", TargetSchema: 11, TargetRevision: 2, Options: m.Options, State: "completed", BackupPath: filepath.Join(f.dir, "pre-upgrade-schema10.age")}
	r.Options.Schema = 10
	r.Options.WithHistory = false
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
	requireRollbackSchemaRefusal(t, err)
	text := strings.Join(lines, "\n")
	for _, want := range []string{"cannot apply this schema transition", "v0.30.23-rc3 cannot open schema 11", "matching signed schema-10 release", "schema-10 database-only archive: " + r.BackupPath, "separate empty data volume", "Essential pre-backup: no run history; later changes lost.", "excludes installation Secrets, store data and logs"} {
		if !strings.Contains(text, want) {
			t.Fatalf("recovery review omits %q: %s", want, text)
		}
	}
	if strings.Contains(text, "Before downgrading") {
		t.Fatal("impossible downgrade still offers ordinary prerequisites")
	}
	requireRollbackSchemaRefusal(t, m.Rollback(t.Context()))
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

func requireRollbackSchemaRefusal(t *testing.T, err error) {
	t.Helper()
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Code != "rollback-schema" {
		t.Fatal("rollback did not refuse the schema transition", err)
	}
}

func TestSchema11UpgradeReviewNamesSchema10Recovery(t *testing.T) {
	f, m := maintenanceFixture(t)
	f.charts.History.Deployed.Version = "v0.30.23-rc3"
	f.charts.History.Latest = f.charts.History.Deployed
	setInstalledMetadata(t, f, "v0.30.23-rc3", 10)
	m.Options.Schema = 10
	target := loadFixture(t, releaseFor(t, "v0.30.23", 11))
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	text := strings.Join(plan.Plan.Review(), "\n")
	for _, want := range []string{"v0.30.23-rc3 cannot open schema 11", "schema-10 database-only archive: " + f.dir + "/backup-", "matching signed schema-10 release", "separate empty data volume", "Essential pre-backup: no run history; later changes lost."} {
		if !strings.Contains(text, want) {
			t.Fatalf("upgrade recovery review omits %q: %s", want, text)
		}
	}
}
