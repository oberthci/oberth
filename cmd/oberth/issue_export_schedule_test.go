package main

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestIssueExportBackupScheduleOptIn(t *testing.T) {
	app, out, diagnostic := fixture(t, fake.Bindings())
	app.base = filepath.Join(t.TempDir(), "absent")
	if code := app.run(t.Context(), []string{"backup", "--print-schedule", "--export-issues"}); code != 0 {
		t.Fatal(code, diagnostic)
	}
	objects := backupScheduleObjects(t, out.Bytes())
	checkBackupScheduleAuthority(t, objects)
	if bytes.Count(out.Bytes(), []byte(" - --export-issues\n")) != 1 || !bytes.Contains(out.Bytes(), []byte("plaintext")) {
		t.Fatal("missing export option or warning")
	}
}

func TestIssueExportScheduledBackupUsesOneSnapshot(t *testing.T) {
	f := newAccountBackupFixture(t)
	moveOperatorKeysOffProfile(t, f.profile)
	dir := t.TempDir()
	flags := installationFlags("backup")
	if err := flags.Parse([]string{"--in-cluster", "--export-issues", "--directory", dir}); err != nil {
		t.Fatal(err)
	}
	session := installationSession{request: installationRequest{name: "backup", flags: flags}}
	options, _, err := installationStateOptions(session.request)
	if err != nil || !options.WithHistory {
		t.Fatal("missing history", err)
	}
	f.job.Options.WithHistory = true
	if err := session.prepareIssueExport(); err != nil {
		t.Fatal(err)
	}
	defer session.issueFiles.cleanup()
	canonical := exportAccountSnapshot(t, f.job.Options)
	inspector, err := store.NewBackup(filepath.Join(t.TempDir(), "copy.db"))
	if err != nil {
		t.Fatal(err)
	}
	session.attachIssueExport(inspector)
	f.backup.Directory = dir
	f.backup.Source = accountDatabase{client: f.source.client, config: f.job, http: snapshotEndpointFixture(t, canonical), inspector: inspector}
	archive, err := f.engine.BackupAccount(t.Context(), f.job, f.backup)
	if err != nil || archive.SHA256 == "" {
		t.Fatal("backup failed", err)
	}
	if err := session.backupResult(io.Discard, archive, nil); err != nil {
		t.Fatal(err)
	}
	checkScheduledExport(t, archive.Path+".issues.jsonl")
}
func checkScheduledExport(t *testing.T, path string) {
	t.Helper()
	raw, err := readIssueImportFile(path)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := service.DecodeIssueImport(apicontract.IssueImportArgs{JSONL: string(raw)})
	if err != nil || len(batch.Records) != 1 || batch.Records[0].Body != "preserved" || batch.Records[0].Kind != model.IssueManual || batch.Records[0].Branch != "refs/heads/topic" {
		t.Fatal("scheduled export lost issue", err)
	}
	if bytes.Contains(raw, []byte("transient-run")) {
		t.Fatal("export included CI work link")
	}
}

func exportAccountSnapshot(t *testing.T, options stateport.Options) []byte {
	t.Helper()
	db, err := store.Open(t.Context(), defaultFixtureDatabase.Path(t), store.Options{Protocol: options.Protocol, Clock: setupClock})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	issue := model.Issue{}.WithCIOutcome(model.CIIssueOutcome{Repo: "origin/team/repo", Ref: "refs/heads/topic", At: setupClock(), RunID: "transient-run", Body: "preserved"})
	if _, err := db.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, issue); err != nil {
		t.Fatal(err)
	}
	var canonical bytes.Buffer
	if _, err := db.Snapshot(t.Context(), options, &canonical); err != nil {
		t.Fatal(err)
	}
	return canonical.Bytes()
}
