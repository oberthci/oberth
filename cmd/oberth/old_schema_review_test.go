package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestOldSchemaInstallationReviewAdvice(t *testing.T) {
	for _, kind := range []string{"old", "damaged", "wrong-identity", "newer", "damaged-member"} {
		t.Run(kind, func(t *testing.T) { checkOldSchemaReview(t, kind) })
	}
}

func checkOldSchemaReview(t *testing.T, kind string) {
	t.Helper()
	number := 18
	if kind == "newer" {
		number = store.Schema + 1
	}
	f := restoreClusterFixture(t)
	f.release, _ = signedInstallSchema(t, "v0.30.42", number)
	installed := installRestoreSource(t, f)
	configureRestoreSnapshot(t, f)
	source := oldSchemaSnapshot(t, number)
	archive, err := f.engine.BackupInstallation(t.Context(), installer.BackupConfig{Source: source,
		Options: stateport.Options{Schema: number, Protocol: stateport.DefaultProtocol()}, Recipient: installed.Profile.BackupRecipient, Path: filepath.Join(t.TempDir(), "old.age")})
	if err != nil {
		t.Fatal(err)
	}
	identity := installed.Profile.BackupKey
	if kind == "wrong-identity" {
		identity = filepath.Join(t.TempDir(), "private-wrong-identity")
		if err := os.WriteFile(identity, []byte("private-identity-detail"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "damaged" || kind == "damaged-member" {
		archive.SHA256 = damageOldSchemaBundle(t, archive.Path, installed.Profile.BackupKey, kind)
	}
	runOldSchemaReviewCommands(t, kind, archive, identity)
	inspector, err := store.NewBackup(filepath.Join(t.TempDir(), "inspection.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	f.choices.URL = "https://restored.oberth.ci"
	_, err = f.engine.Restore(t.Context(), installer.RestoreConfig{Archive: installer.RestoreReviewConfig{Path: archive.Path, IdentityPath: identity, ExpectedSHA256: archive.SHA256, Inspector: restoreInspector{inspector}, Options: stateport.Options{Schema: store.Schema, Protocol: stateport.DefaultProtocol()}}, Release: f.release, Choices: f.choices, Administrator: []byte("not-used-before-review"), Yes: true})
	if err == nil {
		t.Fatal("staged restore accepted unsupported archive")
	}
	problem := publicerr.Classify(err)
	assertSchemaReviewDiagnostic(t, kind, problem.Reason()+" "+problem.Remedy())
}

func runOldSchemaReviewCommands(t *testing.T, kind string, archive installer.Archive, identity string) {
	t.Helper()
	for _, command := range [][]string{{"backup", "verify"}, {"restore", "--dry-run"}, {"restore", "--yes"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			var diagnostic bytes.Buffer
			app := application{base: t.TempDir(), out: &bytes.Buffer{}, diagnostic: &diagnostic}
			args := append(append([]string{}, command...), "--from", archive.Path, "--identity-file", identity, "--sha256", archive.SHA256)
			code := app.run(t.Context(), args)
			got := diagnostic.String()
			if code == 0 {
				t.Fatal("unsupported backup succeeded", command)
			}
			assertSchemaReviewDiagnostic(t, kind, got)
			if strings.Contains(got, "private-identity-detail") || strings.Contains(got, identity) {
				t.Fatal("refusal leaked private details")
			}
			entries, err := os.ReadDir(app.base)
			if err != nil || len(entries) != 0 {
				t.Fatal("refused review published files", err)
			}
		})
	}
}

func assertSchemaReviewDiagnostic(t *testing.T, kind, got string) {
	t.Helper()
	got = strings.Join(strings.Fields(got), " ")
	if kind == "old" {
		for _, text := range []string{"Backup schema 18 is too old.", "Restore with its release, upgrade via v0.30.58 to this one."} {
			if !strings.Contains(got, text) {
				t.Fatal("old backup lost its recovery advice", got)
			}
		}
		return
	}
	want := "Installation backup review failed. Restore with the same or a newer release, a complete installation backup and its private age identity file."
	if got != want {
		t.Fatal("unrelated failure changed its refusal", kind, got)
	}
}

type schemaSnapshotFixture struct {
	data   []byte
	report stateport.BackupReport
}

func oldSchemaSnapshot(t *testing.T, number int) schemaSnapshotFixture {
	t.Helper()
	path := previousSchemaDatabase(t, 22)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var trigger string
	if err := db.QueryRowContext(t.Context(), `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `DROP TRIGGER protocol_immutable`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE protocol SET schema_number=?`, number); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), trigger); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return schemaSnapshotFixture{data: data, report: stateport.BackupReport{Schema: number, AuditHead: stateport.AuditHead{SHA256: strings.Repeat("a", 64)}, Integrity: true, ForeignKeys: true}}
}

func (s schemaSnapshotFixture) Snapshot(_ context.Context, _ stateport.Options, out io.Writer) (stateport.BackupReport, error) {
	sum := sha256.Sum256(s.data)
	manifest := map[string]any{"format": "oberth.database-backup/v1", "protocol": stateport.DefaultProtocol(), "schema": s.report.Schema, "audit_head": s.report.AuditHead, "integrity": true, "foreign_keys": true,
		"members": []map[string]any{{"name": "oberth.sqlite", "size": len(s.data), "sha256": fmt.Sprintf("%x", sum)}}}
	body, err := json.Marshal(manifest)
	if err != nil {
		return s.report, err
	}
	w := tar.NewWriter(out)
	for _, part := range []struct {
		name string
		body []byte
	}{{"oberth.sqlite", s.data}, {"manifest.json", body}} {
		if err := w.WriteHeader(&tar.Header{Name: part.name, Mode: 0600, Size: int64(len(part.body)), Typeflag: tar.TypeReg}); err != nil {
			return s.report, err
		}
		if _, err := w.Write(part.body); err != nil {
			return s.report, err
		}
	}
	return s.report, w.Close()
}

func damageOldSchemaBundle(t *testing.T, path, identity, kind string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if kind == "damaged" {
		raw[len(raw)-1] ^= 1
	} else {
		raw = damageOldSchemaMember(t, raw, identity)
	}

	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func damageOldSchemaMember(t *testing.T, raw []byte, identity string) []byte {
	t.Helper()

	key, err := os.ReadFile(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	ids, err := age.ParseIdentities(bytes.NewReader(key))
	if err != nil {
		t.Fatal(err)
	}
	in, err := age.Decrypt(bytes.NewReader(raw), ids...)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(in)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	plain = bytes.Replace(plain, []byte("installation-secrets.json"), []byte("installation-broken.json"), 1)
	var encrypted bytes.Buffer
	w, err := age.Encrypt(&encrypted, ids[0].(*age.X25519Identity).Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return encrypted.Bytes()
}
