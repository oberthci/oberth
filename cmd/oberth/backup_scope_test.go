package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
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
	f := newRestoreFixture(t)
	review, err := installer.ReviewRestore(t.Context(), f.config.Archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"backup verify", "restore"} {
		var out bytes.Buffer
		request := installationRequest{name: name, flags: installationFlags(name)}
		if err := printRestoreReview(&out, request, review); err != nil || !strings.Contains(out.String(), "Backup scope: essential\n") {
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
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://server.test"}, Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		var args apicontract.DatabaseBackupArgs
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil || args.WithHistory != history {
			t.Fatal("producer scope was lost", args, err)
		}
		sourceOptions.WithHistory = produced
		var archive bytes.Buffer
		if _, err := backup.Snapshot(r.Context(), sourceOptions, &archive); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(bytes.NewReader(archive.Bytes()))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	return remote, backup
}

func TestBackupScopeMismatchAtRemoteBoundary(t *testing.T) {
	for _, requested := range []bool{false, true} {
		t.Run(map[bool]string{false: "old-server-full", true: "missing-history"}[requested], func(t *testing.T) {
			// The transport behaves like a server that ignores the requested scope.
			remote, backup := backupScopeRemoteResponse(t, requested, !requested)
			defer remote.Close()
			var notes bytes.Buffer
			source := installationSnapshot{remote: remote, inspector: backup, holdNotes: &notes}
			options := backupScopeOptions(t, "backup", requested)
			report, err := source.Snapshot(t.Context(), options, io.Discard)
			if requested {
				if err == nil || !strings.Contains(err.Error(), "Server backup omitted run history.") {
					t.Fatal("missing requested history was accepted", report, err)
				}
			} else {
				if err != nil || report.Essential || notes.String() != "server made a full backup; it does not know backup scopes\n" {
					t.Fatal("old server scope was hidden", report, notes.String(), err)
				}
			}
		})
	}
}

func TestMissingHistoryRefusesPublication(t *testing.T) {
	remote, backup := backupScopeRemoteResponse(t, true, false)
	defer remote.Close()
	source := &installationSnapshot{remote: remote, inspector: backup}
	// Use the full backup writer so a refusal cannot publish a misleading file.
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	config := installer.BackupConfig{Source: source, Options: backupScopeOptions(t, "backup", true), Recipient: key.Recipient().String(), Path: t.TempDir() + "/wrong.age"}
	_, err = installer.Backup(t.Context(), config)
	if err == nil || !strings.Contains(err.Error(), "Server backup omitted run history.") {
		t.Fatal("missing history was published", err)
	}
	if _, err := os.Stat(config.Path); !os.IsNotExist(err) {
		t.Fatal("wrong archive path exists", err)
	}
}
