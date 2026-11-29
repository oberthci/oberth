package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestOfflineRestoreReviewAcceptsPriorSchemaInstallation(t *testing.T) {
	t.Parallel()
	f := restoreClusterFixture(t)
	f.release, _ = signedInstallSchema(t, "v0.30.19", 6)
	installed := installRestoreSource(t, f)
	configureRestoreSnapshot(t, f)
	path := previousUpgradeDatabase(t)
	before := upgradeDatabaseRows(t.Context(), t, path)
	database, err := store.NewBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := f.engine.BackupInstallation(t.Context(), installer.BackupConfig{Source: database,
		Options:   stateport.Options{Schema: 6, Protocol: stateport.DefaultProtocol()},
		Recipient: installed.Profile.BackupRecipient, Path: filepath.Join(t.TempDir(), "prior-full.age")})
	if err != nil {
		t.Fatal("prior installation backup failed", err)
	}
	f.client.ClearActions()
	for _, command := range [][]string{{"backup", "verify"}, {"restore", "--dry-run"}} {
		checkPriorSchemaReview(t, command, archive, installed.Profile.BackupKey)
	}
	if len(f.client.Actions()) != 0 || !reflect.DeepEqual(before, upgradeDatabaseRows(t.Context(), t, path)) {
		t.Fatal("offline review contacted cluster or migrated source database")
	}
}

func checkPriorSchemaReview(t *testing.T, command []string, archive installer.Archive, identity string) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	app := application{base: t.TempDir(), out: &output, diagnostic: &diagnostic}
	args := append(command, "--from", archive.Path, "--identity-file", identity, "--sha256", archive.SHA256, "--output", "json")
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal("current CLI refused a valid prior-schema full backup", command, code, diagnostic.String())
	}
	var review installer.RestoreReview
	if err := json.Unmarshal(output.Bytes(), &review); err != nil || review.Database != archive.Report || review.Database.Schema != 6 || !review.StoreIncluded || review.Secrets != 5 {
		t.Fatal("review changed prior installation evidence", review, err)
	}
	if diagnostic.Len() != 0 {
		t.Fatal("offline review printed diagnostics", diagnostic.String())
	}
	entries, err := os.ReadDir(app.base)
	if err != nil || len(entries) != 0 {
		t.Fatal("offline review published files", err)
	}
}
