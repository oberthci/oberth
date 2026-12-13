package installer_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestSchemaRollbackNamesFullBackupRestoreRecipe(t *testing.T) {
	t.Parallel()
	f, maintenance, _ := interruptedCrossSchemaFixture(t)
	var refusal *installer.Problem
	if err := maintenance.Rollback(t.Context()); !errors.As(err, &refusal) || refusal.Code != "rollback-schema" {
		t.Fatal("schema rollback was not refused", err)
	}
	if len([]rune(refusal.Remedy)) > 120 || !strings.Contains(refusal.Remedy, "oberth restore --yes") || !strings.Contains(refusal.Remedy, "docs/install.md#back-up") {
		t.Fatal("rollback has no bounded runnable restore recipe", refusal.Remedy)
	}
	assertRestoreRecipeContains(t, refusal.Detail, []string{"automatic database-only archive is not a full installation backup", "excludes installation Secrets and store data", f.dir + "/backup-", f.dir + "/backup.agekey", f.dir + "/rollback.json"})
	raw, err := os.ReadFile("../../docs/install.md")
	if err != nil {
		t.Fatal(err)
	}
	_, recipe, found := strings.Cut(string(raw), "## Back up\n")
	if !found {
		t.Fatal("restore recipe link does not resolve")
	}
	assertRestoreRecipeContains(t, recipe, []string{"oberth restore --from <archive>", "--identity-file <age>", "--backup-profile <original>", "--version <source-version>", "--release-dir <signed-releases>", "--context <fresh-context>", "--profile <new-profile>", "--url <url>", "--admin-key-file <admin>", "--unseal-file <share> --yes", "automatic database-only\narchives cannot use this recipe"})
}

func assertRestoreRecipeContains(t *testing.T, text string, facts []string) {
	t.Helper()
	for _, fact := range facts {
		if !strings.Contains(text, fact) {
			t.Fatal("restore recipe omits a required input or backup warning", fact)
		}
	}
}

func TestSchemaRollbackWithoutBackupDoesNotNameAutomaticArchive(t *testing.T) {
	t.Parallel()
	f, maintenance := maintenanceFixture(t)
	target := loadFixture(t, releaseFor(t, "v0.30.25", 2))
	plan, err := maintenance.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	result, err := maintenance.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	if err != nil || result.BackupPath != "" {
		t.Fatal("upgrade without backup failed or wrote an archive", err)
	}
	var refusal *installer.Problem
	if err = maintenance.Rollback(t.Context()); !errors.As(err, &refusal) || refusal.Code != "rollback-schema" {
		t.Fatal("schema rollback was not refused", err)
	}
	assertRestoreRecipeContains(t, refusal.Detail, []string{"Step: read rollback record", "Object: " + f.dir + "/rollback.json", "Changes: none; rollback writes have not started."})
	if !strings.Contains(refusal.Detail, "\nNo pre-upgrade backup was requested.\n") || strings.Contains(refusal.Detail, "automatic database-only archive") || strings.Contains(refusal.Detail, "Encrypted pre-upgrade backup:") {
		t.Fatal("refusal names an automatic archive that was never written", refusal.Detail)
	}
}
