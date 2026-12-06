package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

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
	backup, sourceOptions := restoreDatabaseFixture(t)
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://server.test"}, Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		var args apicontract.DatabaseBackupArgs
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil || args.WithHistory != history {
			t.Fatal("producer scope was lost", args, err)
		}
		sourceOptions.WithHistory = args.WithHistory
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
