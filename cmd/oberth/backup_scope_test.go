package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestBackupScopeSelectionReachesProducer(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"backup", "upgrade"} {
		for _, history := range []bool{false, true} {
			t.Run(command+map[bool]string{false: "-essential", true: "-history"}[history], func(t *testing.T) {
				options := backupScopeOptions(t, command, history)
				remote, backup := backupScopeRemote(t, history)
				defer remote.Close()
				snapshot := installationSnapshot{remote: remote, inspector: backup}
				report, err := snapshot.Snapshot(t.Context(), options, io.Discard)
				if err != nil || report.BackupScope() != options.BackupScope() {
					t.Fatal("archive scope changed", report, err)
				}
			})
		}
	}
}

func TestBackupVerifyAndRestoreShowScope(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	review, err := installer.ReviewRestore(t.Context(), f.config.Archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"backup verify", "restore"} {
		var out bytes.Buffer
		request := installationRequest{name: name, flags: installationFlags(name)}
		if err := printRestoreReview(&out, request, review); err != nil || !strings.Contains(out.String(), "Backup scope: essential\n") || !strings.Contains(out.String(), "Essential restore: run history starts empty.\n") {
			t.Fatal("scope was hidden", name, out.String(), err)
		}
	}
	result, err := f.target.engine.Restore(t.Context(), f.config)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := showInstallation(&out, result); err != nil || !strings.Contains(out.String(), "Backup scope: essential\n") {
		t.Fatal("restored scope was hidden", out.String(), err)
	}
}

func backupScopeOptions(t *testing.T, command string, history bool) stateport.Options {
	t.Helper()
	flags := installationFlags(command)
	if history {
		if err := flags.Parse([]string{"--with-history"}); err != nil {
			t.Fatal(err)
		}
	}
	options, _, err := installationStateOptions(installationRequest{name: command, flags: flags})
	if err != nil || options.WithHistory != history {
		t.Fatal("scope flag was lost", options, err)
	}
	return options
}

func backupScopeRemote(t *testing.T, history bool) (*client.Client, *store.Backup) {
	t.Helper()
	return backupScopeRemoteResponse(t, history, history)
}

func backupScopeRemoteResponse(t *testing.T, history, produced bool) (*client.Client, *store.Backup) {
	t.Helper()
	backup, sourceOptions := restoreDatabaseFixture(t)
	sourceOptions.WithHistory = produced
	return backupScopeClient(t, backup, sourceOptions, history), backup
}

func backupScopeClient(t *testing.T, backup *store.Backup, sourceOptions stateport.Options, history bool) *client.Client {
	t.Helper()
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://server.test"}, Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		var args apicontract.DatabaseBackupArgs
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil || args.WithHistory != history {
			t.Fatal("producer scope was lost", args, err)
		}
		var archive bytes.Buffer
		if _, err := backup.Snapshot(r.Context(), sourceOptions, &archive); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(bytes.NewReader(archive.Bytes()))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	return remote
}

func TestBackupScopeContentAtRemoteBoundary(t *testing.T) {
	t.Parallel()
	for _, requested := range []bool{false, true} {
		t.Run(map[bool]string{false: "old-server-full", true: "empty-history"}[requested], func(t *testing.T) {
			// The transport behaves like a server that ignores the requested scope.
			remote, backup := backupScopeRemoteResponse(t, requested, !requested)
			defer remote.Close()
			var notes bytes.Buffer
			source := installationSnapshot{remote: remote, inspector: backup, holdNotes: &notes}
			options := backupScopeOptions(t, "backup", requested)
			report, err := source.Snapshot(t.Context(), options, io.Discard)
			if requested {
				if err != nil || !report.Essential || notes.Len() != 0 {
					t.Fatal("essential content refused for history request", report, notes.String(), err)
				}
			} else {
				if err != nil || report.Essential || notes.String() != "server made a full backup; it does not know backup scopes\n" {
					t.Fatal("old server scope was hidden", report, notes.String(), err)
				}
			}
		})
	}
}

// A lossless page copy still has essential content immediately after an
// essential restore. Publish it successfully without any intervening activity.
func TestHistoryBackupAfterEssentialRestoreWithoutActivity(t *testing.T) {
	t.Parallel()
	backup, options := restoreDatabaseFixture(t)
	var archive bytes.Buffer
	if _, err := backup.Snapshot(t.Context(), options, &archive); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "restored.sqlite")
	if _, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: path}, &archive); err != nil {
		t.Fatal(err)
	}
	restored, err := store.NewBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	options.WithHistory = true
	remote := backupScopeClient(t, restored, options, true)
	defer remote.Close()
	var notes bytes.Buffer
	source := &installationSnapshot{remote: remote, inspector: restored, holdNotes: &notes}
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	config := installer.BackupConfig{Source: source, Options: backupScopeOptions(t, "backup", true), Recipient: key.Recipient().String(), Path: filepath.Join(t.TempDir(), "history.age")}
	result, err := installer.Backup(t.Context(), config)
	if err != nil || !result.Report.Essential || notes.Len() != 0 {
		t.Fatal("lossless history backup after essential restore failed", result, notes.String(), err)
	}
	if info, err := os.Stat(config.Path); err != nil || info.Size() == 0 {
		t.Fatal("history archive was not published", err)
	}
}
