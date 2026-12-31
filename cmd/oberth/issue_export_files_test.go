package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
)

func TestIssueExportImportNotice(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var files issueFiles
		if err := files.addToBackup(model.IssueImportRecord{VerifyLive: enabled}); err != nil || files.writeErr != nil {
			t.Fatal(err, files.writeErr)
		}
		raw, err := json.Marshal(files.summary)
		if err != nil || strings.Contains(string(raw), "import_notice") != enabled {
			t.Fatal("wrong notice in export summary", string(raw), err)
		}
		var out strings.Builder
		err = printBackupResult(&out, installer.Archive{DryRun: true}, &files.summary)
		if err != nil || strings.Contains(out.String(), "verify_live require schema 36") != enabled {
			t.Fatal("wrong notice in backup", out.String(), err)
		}
	}
}

func TestIssueExportSplitsEscapedRequests(t *testing.T) {
	dir := t.TempDir()
	f, err := newIssueFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.cleanup()
	at := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	v := model.IssueImportRecord{Kind: model.IssueManual, CreatedAt: at, UpdatedAt: at, Occurrences: 1, Upstream: "origin", Title: "quoted", State: model.IssueOpen, Body: strings.Repeat(`"\`, 23000)}
	for id := int64(18); id > 0; id-- {
		v.ID = id
		if err := f.add(v); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "issues.jsonl")
	checkExportCollision(t, f, path)
	path += ".new"
	if err := f.publish(path); err != nil {
		t.Fatal(err)
	}
	if f.summary.Files < 3 {
		t.Fatal("escaped request limit ignored")
	}
	checkExportParts(t, f, path, v.Body)
	v.Body = strings.Repeat("x", model.IssueBytes)
	if err := f.add(v); err == nil {
		t.Fatal("silently shortened oversized record")
	}
}

func checkExportCollision(t *testing.T, f *issueFiles, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.publish(path); err == nil {
		t.Fatal("replaced existing destination")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "original" {
		t.Fatal("lost original")
	}
	if _, err := os.Stat(issuePartPath(path, 2)); !os.IsNotExist(err) {
		t.Fatal("partial export left behind")
	}
}

func checkExportParts(t *testing.T, f *issueFiles, path, body string) {
	t.Helper()
	expected := int64(18)
	for i := 1; i <= f.summary.Files; i++ {
		name := issuePartPath(path, i)
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("file is not private", err)
		}
		raw, err := readIssueImportFile(name)
		if err != nil {
			t.Fatal(err)
		}
		q := apicontract.IssueImportArgs{JSONL: string(raw), DryRun: true}
		wire, err := json.Marshal(q)
		if err != nil || len(wire) > apicontract.RequestBytes {
			t.Fatal("request exceeds import limit")
		}
		batch, err := service.DecodeIssueImport(q)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range batch.Records {
			if row.ID != expected || row.Body != body {
				t.Fatal("lost or reordered data")
			}
			expected--
		}
	}
	if expected != 0 {
		t.Fatal("missing records")
	}
}

func TestIssueExportFailureLeavesEncryptedBackupAvailable(t *testing.T) {
	dir := t.TempDir()
	files, err := newIssueFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.cleanup()
	session := installationSession{issueFiles: files}
	bad := model.IssueImportRecord{ID: 1, Body: strings.Repeat("x", model.IssueBytes)}
	if err := files.addToBackup(bad); err != nil {
		t.Fatal("interrupted archive", err)
	}
	archive := filepath.Join(dir, "snapshot.age")
	if err := session.publishIssueExport(archive); err == nil {
		t.Fatal("hidden issue export failure")
	}
	if _, err := os.Stat(archive + ".issues.jsonl"); !os.IsNotExist(err) {
		t.Fatal("partial output")
	}
}
