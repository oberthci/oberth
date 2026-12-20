package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRollbackReviewShowsRecordAndExistingCommandWithoutWrites(t *testing.T) {
	t.Parallel()
	f := signedMaintenanceFixture(t)
	upgradeSignedFixture(t, &f)
	record := filepath.Join(f.session.app.base, "installed", "rollback.json")
	before, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	history, applies := f.charts.History, len(f.charts.Applies)
	for _, args := range [][]string{{"rollback"}, {"rollback", "--dry-run"}, {"rollback", "--dry-run", "--yes"}} {
		app, out, diagnostic := f.rollbackApplication(t)
		code := app.run(t.Context(), args)
		if (code == 0) != (len(args) > 1) {
			t.Fatal("review result", code, diagnostic)
		}
		for _, text := range []string{record, "Rollback: v0.30.25 -> v0.30.24", "Source: v0.30.25; revision 2; schema", "Target: v0.30.24; revision 1; schema", "State: completed"} {
			if !strings.Contains(out.String(), text) {
				t.Error("missing record field", text, out)
			}
		}
		if len(args) == 1 && !strings.Contains(diagnostic.String(), "oberth rollback --dry-run") {
			t.Fatal("remedy cannot be run", diagnostic)
		}
		after, err := os.ReadFile(record)
		if err != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(history, f.charts.History) || len(f.charts.Applies) != applies {
			t.Fatal("review wrote state", err)
		}
	}
}

func TestRollbackDryRunAndYesRefuseSchemaChange(t *testing.T) {
	f := signedMaintenanceFixture(t)
	upgradeSignedFixture(t, &f)
	path := filepath.Join(f.session.app.base, "installed", "rollback.json")
	before := prepareCrossSchemaRollbackRecord(t, path)

	applies := len(f.charts.Applies)
	want := "Rollback across a database schema change is unavailable."
	app, _, diagnostics := f.rollbackApplication(t)
	yes := app.run(t.Context(), []string{"rollback", "--yes"})
	if yes == 0 || !strings.Contains(diagnostics.String(), want) {
		t.Fatalf("rollback --yes: code %d, %s", yes, diagnostics)
	}
	app, _, diagnostics = f.rollbackApplication(t)
	dry := app.run(t.Context(), []string{"rollback", "--dry-run"})
	if dry != yes || !strings.Contains(diagnostics.String(), want) || !strings.Contains(diagnostics.String(), "oberth restore --yes") {
		t.Fatalf("rollback --dry-run: code %d, want %d, %s", dry, yes, diagnostics)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || len(f.charts.Applies) != applies {
		t.Fatalf("schema refusal changed installation: %v", err)
	}
}

func prepareCrossSchemaRollbackRecord(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record installer.Record
	if err := json.Unmarshal(body, &record); err != nil {
		t.Fatal(err)
	}
	record.TargetSchema = record.Options.Schema + 1
	before, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}

	return before
}
