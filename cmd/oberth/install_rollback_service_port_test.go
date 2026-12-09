package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	chartfake "github.com/oberthci/oberth/internal/installer/fake"
	"github.com/oberthci/oberth/internal/stateport"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// The published chart stays byte-for-byte intact; only its release envelope
// uses the test signer. The command dispatches through the real rollback path.
func TestRollbackCommandServicePortRemedyWithArchivedPreviousChart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, rollbackArchivedServicePortRemedy)
}

func rollbackArchivedServicePortRemedy(t *testing.T) {
	t.Helper()
	f, previous := archivedServicePortMaintenance(t)
	m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options, AuthorityGrants: func(ctx context.Context) ([]stateport.GrantChange, error) { return nil, ctx.Err() }}
	upgradeServicePortFixture(t, m, servicePortUpgrade{f.target, "v0.30.18", 443})
	app, out, diagnostic := f.rollbackApplication(t)
	path := filepath.Join(app.base, "installed", "rollback.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	history, applies := f.charts.History, len(f.charts.Applies)
	code := app.run(t.Context(), []string{"rollback", "--release-dir", f.previous, "--yes"})
	after, err := os.ReadFile(path)
	if code != 1 || err != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(history, f.charts.History) || len(f.charts.Applies) != applies {
		t.Fatal("refused rollback changed the installation", code, err, out, diagnostic)
	}
	assertRollbackServicePortRemedy(t, diagnostic.String())
	// Follow the remedy: explicitly upgrade to the earlier release at its fixed port.
	upgradeServicePortFixture(t, m, servicePortUpgrade{f.previous, previous.Version(), 8443})
	last := f.charts.Applies[len(f.charts.Applies)-1]
	if last.Chart.Metadata.AppVersion != "v0.30.17" || f.charts.History.Latest.Values["servicePort"] != nil {
		t.Fatal("remedy did not apply the archived chart with its declared values")
	}
	files, err := installer.Render(last.Chart, last.Values, last.Namespace)
	if err != nil || !strings.Contains(files["oberth/templates/server.yaml"], "port: 8443") {
		t.Fatal("remedy did not restore the fixed Service port", err, files)
	}
}

func assertRollbackServicePortRemedy(t *testing.T, diagnostic string) {
	t.Helper()
	for _, text := range []string{"Rollback needs the default Service port.", "oberth upgrade --version <earlier-version> --service-port 8443", "HTTPS Service port: 443", "v0.30.17"} {
		if !strings.Contains(strings.Join(strings.Fields(diagnostic), " "), text) {
			t.Fatal("rollback lost its service-port remedy", text, diagnostic)
		}
	}
}

func archivedServicePortMaintenance(t *testing.T) (signedMaintenance, installer.Release) {
	t.Helper()
	body, err := os.ReadFile("../../internal/installer/testdata/oberth-v0.30.17.tgz")
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(body)) != "8179ba3ff6047727084e5afc463e2fc345adbc4e98ba15037b626062b7b47158" {
		t.Fatal("published previous chart checksum differs", err)
	}
	previous, directory := signedInstallArchive(t, "v0.30.17", body)
	base := t.TempDir()
	engine, charts := offlineInstallEngine(t, base)
	engine.Timeout = time.Second
	engine.Charts = readyArchivedChart{charts}
	// Use an explicit hold cap while testing archived Service ports.
	choices := installer.Choices{Context: "chosen", Store: new(false), StoreAddress: "https://external.oberth.svc",
		Values: map[string]any{"assist": map[string]any{"ttl_seconds": 2400}}}
	plan, err := engine.Prepare(t.Context(), previous, choices)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	installed, err := engine.Apply(t.Context(), plan, plan.Digest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Keep this port guard within the archived chart's schema. Schema-changing
	// rollback is refused independently before the Service-port check.
	_, target := signedInstallSchema(t, "v0.30.18", 6)
	return signedMaintenance{session: installationSession{engine: engine, app: application{base: base}, choices: choices, profile: installed.Profile, name: "installed", options: stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: 6}}, charts: charts, previous: directory, target: target}, previous
}

type servicePortUpgrade struct {
	directory, version string
	port               int
}

func upgradeServicePortFixture(t *testing.T, m installer.Maintenance, upgrade servicePortUpgrade) {
	t.Helper()
	flags := installationFlags("upgrade")
	if err := flags.Parse([]string{"--version", upgrade.version, "--release-dir", upgrade.directory, "--service-port", fmt.Sprint(upgrade.port)}); err != nil {
		t.Fatal(err)
	}
	r := installationRequest{name: "upgrade", flags: flags}
	release, err := installationRelease(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	choices := r.choices()
	choices.Context = m.Engine.Cluster.Context
	plan, err := m.PlanUpgrade(t.Context(), release, choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
}

// These port/sizing fixtures model an immediate successful rollout of each
// archived or current chart. Other fixtures retain control of native progress.
type readyArchivedChart struct{ *chartfake.Chart }

func (c readyArchivedChart) Apply(ctx context.Context, r installer.ChartRequest) error {
	if err := c.Chart.Apply(ctx, r); err != nil {
		return err
	}
	for _, object := range []struct {
		resource schema.GroupVersionResource
		name     string
	}{
		{appsv1.SchemeGroupVersion.WithResource("deployments"), "oberth"},
		{corev1.SchemeGroupVersion.WithResource("pods"), "oberth-server"},
	} {
		if err := c.Client.Tracker().Delete(object.resource, r.Namespace, object.name); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	repository, _ := r.Chart.Values["imageRepository"].(string)
	digest, _ := r.Chart.Values["imageDigest"].(string)
	chartfake.Server(c.Client, r.Namespace, repository+"@"+digest)
	return nil
}
