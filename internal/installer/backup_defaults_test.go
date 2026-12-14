package installer_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/secretstore"
)

func TestBootstrapResumeRepairsSnapshotAccessBeforeRevocation(t *testing.T) {
	t.Parallel()
	f, backend := storeEngine(t)
	backend.Fail = "/auth/token/revoke-self"
	p := prepare(t, f)
	if _, err := f.engine.Apply(t.Context(), p, p.Digest(), nil); err == nil {
		t.Fatal("fixture did not preserve bootstrap authority")
	}
	delete(backend.Resources, "/sys/policies/acl/oberth-backup")
	delete(backend.Resources, "/auth/kubernetes/role/oberth-backup")
	backend.Fail = ""
	before := len(backend.Calls)
	apply(t, f, prepare(t, f))
	for _, path := range []string{"/sys/policies/acl/oberth-backup", "/auth/kubernetes/role/oberth-backup"} {
		if backend.Resources[path] == nil {
			t.Fatal("saved bootstrap was revoked before snapshot access was provisioned", path)
		}
	}
	for _, call := range backend.Calls[before:] {
		if call.Method != "GET" && call.Path != "/auth/token/revoke-self" && call.Path != "/sys/policies/acl/oberth-backup" && call.Path != "/auth/kubernetes/role/oberth-backup" {
			t.Fatal("snapshot repair wrote unrelated store state", call)
		}
	}
	if !backend.Revoked || backend.Calls[len(backend.Calls)-1].Path != "/auth/token/revoke-self" {
		t.Fatal("bootstrap repair reported success before revocation")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "store-init.json")); !os.IsNotExist(err) {
		t.Fatal("bootstrap repair retained its root token", err)
	}
}

func TestFreshInstallReviewsDefaultSnapshotProvisioning(t *testing.T) {
	t.Parallel()
	f := setup(t)
	p := prepare(t, f)
	text := strings.Join(p.Review(), "\n")
	if !strings.Contains(text, "run oberth backup after installation.") || !strings.Contains(text, installer.BackupLogHint) {
		t.Fatal("fresh review omitted backup defaults or log exclusion", text)
	}
}

func TestSnapshotPermissionRefusalKeepsRetainedArchives(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			snapshotPermissionRefusal(t, status)
		})
	}
}

func snapshotPermissionRefusal(t *testing.T, status int) {
	t.Helper()
	f := setup(t)
	installed := apply(t, f, prepare(t, f))
	installSnapshotFixture(t, f)
	f.engine.OpenStore = func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
		client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: snapshotHTTP(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/sys/storage/raft/snapshot" {
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private snapshot diagnostic"))}, nil
			}
			return installationSnapshotResponse(t, r)
		})})
		return client, func() {}, err
	}
	database, options := backupFixture(t)
	dir, kept := retainedArchiveFixture(t)
	_, err := f.engine.BackupInstallation(t.Context(), installer.BackupConfig{Source: database, Options: options, Recipient: installed.Profile.BackupRecipient, Directory: dir, Keep: 1})
	checkStoreAccessRefusal(t, err, dir, kept)
	if strings.Contains(err.Error(), "private snapshot diagnostic") {
		t.Fatal("snapshot refusal exposed the private response")
	}
}

func TestUpgradeReviewReportsSnapshotReadAccess(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name string
		code int
		want string
	}{
		{"ready", 200, "Full backup: bundled-store snapshot access verified."},
		{"forbidden", 403, "Full backup: unavailable; store snapshot access is missing."},
		{"unknown", 503, "Full backup: unverified; store access check failed."},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			upgradeSnapshotReview(t, scenario.code, scenario.want)
		})
	}
}

func upgradeSnapshotReview(t *testing.T, code int, want string) {
	t.Helper()
	f, m := maintenanceFixture(t)
	installSnapshotReviewFixture(t, f, &code)
	before, applies := directoryBytes(t, f.dir), len(f.charts.Applies)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	text := strings.Join(p.Plan.Review(), "\n")
	if !strings.Contains(text, want) || !strings.Contains(text, installer.BackupLogHint) || !strings.Contains(text, "Automatic upgrade backups are database-only") || strings.Contains(text, "private snapshot diagnostic") {
		t.Fatal("review hid backup readiness or coverage", text)
	}
	if code == 403 && !strings.Contains(text, "--config FILE --ca-file FILE --token-file FILE; retry.") {
		t.Fatal("review remedy cannot run", text)
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || len(f.charts.Applies) != applies {
		t.Fatal("backup review changed installation state")
	}
}

func installSnapshotReviewFixture(t *testing.T, f fixture, code *int) {
	t.Helper()
	state := f.engine.OpenStore
	installSnapshotFixture(t, f)
	f.engine.OpenStore = func(ctx context.Context, cfg secretstore.Config) (*secretstore.Client, func(), error) {
		// State review uses the installed store; the backup probe uses only its projection.
		if cfg.Mount != "" {
			return state(ctx, cfg)
		}
		client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: snapshotHTTP(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/sys/storage/raft/snapshot" {
				return &http.Response{StatusCode: *code, Body: io.NopCloser(strings.NewReader("private snapshot diagnostic"))}, nil
			}
			return installationSnapshotResponse(t, r)
		})})
		return client, func() {}, err
	}
}

func TestUpgradeBackupReviewUsesTheDeployedStore(t *testing.T) {
	t.Parallel()
	f, m := maintenanceFixture(t)
	installSnapshotFixture(t, f)
	external := false
	f.choices.Store, f.choices.StoreAddress = &external, "https://external.oberth.svc"
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if !strings.Contains(strings.Join(p.Plan.Review(), "\n"), "Full backup: bundled-store snapshot access verified.") {
		t.Fatal("backup review used target store settings instead of the deployed store", p.Plan.Review())
	}
}
