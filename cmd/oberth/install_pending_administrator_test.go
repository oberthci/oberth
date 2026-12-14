package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	chartfake "github.com/oberthci/oberth/internal/installer/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func TestUpgradeCommandResumesPublishedAdministrator(t *testing.T) {
	for _, schema := range []int{22, store.Schema} {
		t.Run(map[int]string{22: "schema migration", store.Schema: "same schema"}[schema], func(t *testing.T) {
			t.Parallel()
			f, peer := pendingAdministratorFixture(t, schema)
			pending := pendingInstallationProfile(t, f.session.app.base)
			f.session.profile = pending
			before := pendingUpgradeFiles(t, f.session.app.base)
			history, applies := f.charts.History, len(f.charts.Applies)
			f.session.engine.Cluster.Client.(*kubefake.Clientset).ClearActions()
			app, out, diagnostic := pendingUpgradeApplication(t, f)
			args := []string{"upgrade", "--version", "v0.30.25", "--release-dir", f.target}
			if code := app.run(t.Context(), append(args, "--dry-run")); code != 0 {
				t.Fatal("pending administrator prevented upgrade review", code, out, diagnostic)
			}
			if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Full backup: unverified during administrator handoff.") {
				t.Fatal("pending review omitted unverified backup access", out)
			}
			if !reflect.DeepEqual(before, pendingUpgradeFiles(t, app.base)) || !reflect.DeepEqual(history, f.charts.History) || len(f.charts.Applies) != applies {
				t.Fatal("dry-run completed or changed the pending handoff")
			}
			assertPendingReviewReadsOnly(t, f)
			if code := app.run(t.Context(), append(args, "--yes")); code != 0 {
				t.Fatal("pending administrator prevented upgrade completion", code, out, diagnostic)
			}
			finished := pendingInstallationProfile(t, app.base)
			if finished.BootstrapPending || finished.PreviousAdminKey != "" || finished.AdminKey != pending.AdminKey || len(f.charts.Applies) != applies+1 {
				t.Fatal("upgrade discarded the staged administrator or repeated chart apply")
			}
			peer.assertHandoff(t, finished)
		})
	}
}

func TestPendingAdministratorReadinessDoesNotStartServer(t *testing.T) {
	t.Parallel()
	f, peer := pendingAdministratorFixture(t, 22)
	err := f.session.engine.CheckEndpoint(t.Context(), f.session.profile)
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Code != "starting" {
		t.Fatal("readiness probe performed server startup", err)
	}
	if schema := upgradeDatabaseRows(t.Context(), t, peer.database)[0]; schema != "22" {
		t.Fatal("readiness probe migrated the database", schema)
	}
}

func TestPendingUpgradeCannotRecoverWithRevokedAuthority(t *testing.T) {
	t.Parallel()
	f, peer := pendingAdministratorFixture(t, store.Schema)
	f.session.profile = pendingInstallationProfile(t, f.session.app.base)
	peer.mu.Lock()
	peer.accepted = [32]byte{}
	peer.mu.Unlock()
	before := pendingUpgradeFiles(t, f.session.app.base)
	history, applies := f.charts.History, len(f.charts.Applies)
	for _, flag := range []string{"--dry-run", "--yes"} {
		f.session.engine.Cluster.Client.(*kubefake.Clientset).ClearActions()
		app, _, diagnostic := pendingUpgradeApplication(t, f)
		if code := app.run(t.Context(), []string{"upgrade", "--version", "v0.30.25", "--release-dir", f.target, flag}); code != 1 || !strings.Contains(diagnostic.String(), "Cannot read the live database schema.") {
			t.Fatal("revoked source authority was accepted", code, diagnostic)
		}
		assertPendingReviewReadsOnly(t, f)
	}
	if !reflect.DeepEqual(before, pendingUpgradeFiles(t, f.session.app.base)) || !reflect.DeepEqual(history, f.charts.History) || len(f.charts.Applies) != applies {
		t.Fatal("revoked source authority changed the pending upgrade")
	}
}

func TestOfflineRollbackDoesNotRequirePreviousAdministratorCertificate(t *testing.T) {
	t.Parallel()
	f, peer := pendingAdministratorFixture(t, store.Schema)
	f.session.profile = pendingInstallationProfile(t, f.session.app.base)
	previous, err := f.session.engine.Credentials.PreviousAdministrator(f.session.engine.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(previous.AdminCert); err != nil {
		t.Fatal(err)
	}
	app, _, diagnostic := pendingUpgradeApplication(t, f)
	if code := app.run(t.Context(), []string{"rollback", "--release-dir", f.previous, "--yes"}); code != 0 {
		t.Fatal("offline rollback required a source server certificate", code, diagnostic)
	}
	profile := pendingInstallationProfile(t, app.base)
	if profile.BootstrapPending || profile.PreviousAdminKey != "" || f.charts.History.Latest.Version != "v0.30.25" {
		t.Fatal("rollback did not finish the pending administrator handoff")
	}
	if _, err = peer.oldClient.InstallationState(t.Context()); err == nil {
		t.Fatal("rollback retained previous administrator authority")
	}
}

func pendingAdministratorFixture(t *testing.T, schema int) (signedMaintenance, *pendingAdministratorServer) {
	t.Helper()
	base := t.TempDir()
	engine, charts := offlineInstallEngine(t, base)
	// The native TLS client verifies server validity against the wall clock.
	now := (client.Config{}).Time()
	engine.Now = func() time.Time { return now }
	peer := newPendingAdministratorServer(t, engine, schema)
	version := map[int]string{22: "v0.30.24", store.Schema: "v0.30.25"}[schema]
	earlier, previous := signedInstallSchema(t, version, schema)
	choices := installer.Choices{Context: "chosen", URL: peer.address()}
	p, err := engine.Prepare(t.Context(), earlier, choices)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	installed, err := engine.Apply(t.Context(), p, p.Digest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer.start(t, installed.Profile)
	_, target := signedInstallSchema(t, "v0.30.25", store.Schema)
	f := signedMaintenance{session: installationSession{engine: engine, app: application{base: base, config: client.Config{Now: engine.Now}}, choices: choices,
		profile: installed.Profile, name: "installed", options: stateport.Options{Schema: schema, Protocol: stateport.DefaultProtocol()}}, charts: charts, previous: previous, target: target}
	interruptAdministratorPublication(t, f)
	// Migration belongs to fake server startup, before the bounded readiness
	// observation. Keep the probe from rebuilding its own fixture under load.
	started := false
	engine.Charts = schemaMigrationChart{ChartPort: engine.Charts, start: func() error {
		ctx, cancel := testwait.Context(t)
		defer cancel()
		s, err := store.Open(ctx, peer.database, store.DefaultOptions(engine.Now))
		if err != nil {
			return err
		}
		if err = s.Close(); err != nil {
			return err
		}
		if got := upgradeDatabaseRows(ctx, t, peer.database)[0]; got != fmt.Sprint(store.Schema) {
			t.Fatal("fixture server startup did not migrate the database", got)
		}
		started = true
		return nil
	}}
	engine.CheckEndpoint = func(ctx context.Context, profile installer.Profile) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !started {
			return installer.NewProblem("starting", nil, "")
		}
		peer.accept(t, profile)
		return nil
	}
	return f, peer
}

func interruptAdministratorPublication(t *testing.T, f signedMaintenance) {
	t.Helper()
	interrupted := true
	f.session.engine.Cluster.Client.(*kubefake.Clientset).PrependReactor("update", "secrets", func(a ktest.Action) (bool, runtime.Object, error) {
		if interrupted && a.(ktest.UpdateAction).GetObject().(*core.Secret).Name == "oberth-admin" {
			return true, nil, errors.New("interrupted after administrator profile publication")
		}
		return false, nil, nil
	})
	app, _, _ := pendingUpgradeApplication(t, f)
	if code := app.run(t.Context(), []string{"upgrade", "--version", "v0.30.25", "--release-dir", f.target, "--yes"}); code != 1 {
		t.Fatal("fixture did not interrupt the upgrade", code)
	}
	interrupted = false
	profile := pendingInstallationProfile(t, app.base)
	if !profile.BootstrapPending || profile.PreviousAdminKey != f.session.profile.AdminKey || profile.AdminKey == f.session.profile.AdminKey {
		t.Fatal("fixture did not publish the staged administrator")
	}
}

func pendingUpgradeApplication(t *testing.T, f signedMaintenance) (application, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	app := f.session.app
	app.in, app.out, app.diagnostic = strings.NewReader(""), &out, &diagnostic
	app.install = func(ctx context.Context, request installationRequest, in io.Reader, output io.Writer) error {
		session := f.session
		session.app, session.request, session.input = app, request, bufio.NewScanner(in)
		return session.dispatch(ctx, in, output)
	}
	return app, &out, &diagnostic
}

func pendingInstallationProfile(t *testing.T, base string) installer.Profile {
	t.Helper()
	p, err := readInstallationProfile(filepath.Join(base, "installed"), false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func pendingUpgradeFiles(t *testing.T, base string) map[string]string {
	t.Helper()
	result := make(map[string]string)
	dir := filepath.Join(base, "installed")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		result[entry.Name()] = ""
		if strings.HasSuffix(entry.Name(), ".json") {
			body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			result[entry.Name()] = string(body)
		}
	}
	return result
}

func assertPendingReviewReadsOnly(t *testing.T, f signedMaintenance) {
	t.Helper()
	for _, action := range f.session.engine.Cluster.Client.(*kubefake.Clientset).Actions() {
		if action.GetVerb() != "get" && action.GetVerb() != "list" && !chartfake.DryRunService(action) {
			t.Fatal("pending review wrote cluster state", action.GetResource())
		}
	}
}
