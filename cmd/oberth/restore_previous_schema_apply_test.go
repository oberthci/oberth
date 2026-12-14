package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestRestoreYesPriorSchemaUsesSourceRelease(t *testing.T) {
	t.Parallel()
	archive, profile, source := priorSchemaRestoreArchive(t)
	_, target := signedInstallSchema(t, "v0.30.58", store.Schema)
	for _, tc := range []struct {
		version, directory, reason string
		reads                      int32
	}{
		{"v0.30.48", source, "Restore target is already in use.", 2},
		{"v0.30.58", target, "Installation restore input is incomplete or incompatible.", 0},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var diagnostic bytes.Buffer
			app := application{base: t.TempDir(), out: &bytes.Buffer{}, diagnostic: &diagnostic}
			if err := os.Chmod(app.base, 0700); err != nil {
				t.Fatal(err)
			}
			reads := occupiedRestoreTarget(t, &app)
			args := []string{"restore", "--yes", "--from", archive.Path, "--identity-file", profile.BackupKey,
				"--sha256", archive.SHA256, "--version", tc.version, "--release-dir", tc.directory,
				"--context", "fresh", "--profile", "restored", "--url", "https://restored.oberth.ci",
				"--admin-key-file", profile.AdminKey, "--unseal-file", profile.RecoveryKey}
			if code := app.run(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), tc.reason) || reads.Load() != tc.reads {
				t.Fatal("restore did not validate the source schema before checking the target", code, reads.Load(), diagnostic.String())
			}
		})
	}
}

func priorSchemaRestoreArchive(t *testing.T) (installer.Archive, installer.Profile, string) {
	t.Helper()
	f := restoreClusterFixture(t)
	var directory string
	f.release, directory = signedInstallSchema(t, "v0.30.48", 22)
	installed := installRestoreSource(t, f)
	configureRestoreSnapshot(t, f)
	database, err := store.NewBackup(previousUpgradeDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := f.engine.BackupInstallation(t.Context(), installer.BackupConfig{Source: database,
		Options:   stateport.Options{Schema: 22, Protocol: stateport.DefaultProtocol()},
		Recipient: installed.Profile.BackupRecipient, Path: filepath.Join(t.TempDir(), "prior-full.age")})
	if err != nil {
		t.Fatal(err)
	}
	return archive, installed.Profile, directory
}

// The occupied namespace stops restore immediately after release/schema
// validation in prepareRestore, before any target writes or chart discovery.
func occupiedRestoreTarget(t *testing.T, app *application) *atomic.Int32 {
	t.Helper()
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || (r.URL.Path != "/api/v1/namespaces/kube-system" && r.URL.Path != "/api/v1/namespaces/oberth") {
			t.Errorf("unexpected restore target request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		reads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "v1", "kind": "Namespace",
			"metadata": map[string]string{"name": filepath.Base(r.URL.Path), "uid": "fresh-cluster"}})
	}))
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	data := `{"apiVersion":"v1","kind":"Config","clusters":[{"name":"fresh","cluster":{"server":"` + server.URL + `"}}],"contexts":[{"name":"fresh","context":{"cluster":"fresh"}}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	app.env = func(name string) string {
		if name == "KUBECONFIG" {
			return path
		}
		return ""
	}
	return &reads
}
