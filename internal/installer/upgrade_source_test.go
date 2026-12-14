package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
)

func storeUpgradeFixture(t *testing.T, version string) (fixture, *storefake.Store, installer.Maintenance) {
	t.Helper()
	f, backend := storeEngine(t)
	apply(t, f, prepare(t, f))
	f.charts.History.Deployed.Version = version
	f.charts.History.Latest = f.charts.History.Deployed
	setInstalledMetadata(t, f, "local", 1)
	source, options := backupFixture(t)
	m := installer.Maintenance{Engine: f.engine, Source: source, Options: options, ReleaseFiles: func(ctx context.Context, version string) (fs.FS, error) {
		return releaseFor(t, version, 1).files, ctx.Err()
	}, ActiveRuns: func(context.Context, string) (int, error) { return 0, nil }}
	return f, backend, m
}

func TestBundledStoreUpgradeRefusesOldSource(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v0.0.9", "v0.30.0", "v0.30.20", "v0.30.21"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			f, backend, m := storeUpgradeFixture(t, version)
			target := loadFixture(t, releaseFor(t, "v0.30.29", 1))
			before, history, applies := directoryBytes(t, f.dir), jsonOf(t, f.charts.History), len(f.charts.Applies)
			calls := len(backend.Calls)
			f.client.ClearActions()
			p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
			if p != nil {
				p.Plan.Close()
				t.Fatal("old source returned a plan")
			}
			assertOldUpgradeSource(t, err)
			if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || history != jsonOf(t, f.charts.History) || applies != len(f.charts.Applies) {
				t.Fatal("refusal changed the installation")
			}
			assertNoRootGeneration(t, backend.Calls[calls:])
			for _, action := range f.client.Actions() {
				if !readOnly(action) {
					t.Fatal("refusal wrote cluster state", action)
				}
			}
		})
	}
}

func assertOldUpgradeSource(t *testing.T, err error) {
	t.Helper()
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Reason != "Upgrade source is older than v0.30.22." || len(refusal.Reason) > 40 {
		t.Fatal("old source lost its complete refusal", err)
	}
	for _, command := range []string{"oberth install", "oberth restore --yes", "docs/install.md#back-up"} {
		if !strings.Contains(refusal.Remedy, command) {
			t.Fatal("old source lost its fresh-install restore remedy", refusal.Remedy)
		}
	}
}

func TestSupportedStoreUpgradeKeepsConfigAndPodTemplate(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v0.30.22", "v0.30.27", "v0.30.28"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			f, backend, m := storeUpgradeFixture(t, version)
			source := f.charts.Applies[len(f.charts.Applies)-1]
			before := len(backend.Calls)
			// Neither review, upgrade nor ready completion needs the saved share.
			if err := os.Remove(filepath.Join(f.dir, "recovery")); err != nil {
				t.Fatal(err)
			}
			target := loadFixture(t, releaseFor(t, "v0.30.29", 1))
			p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Plan.Close()
			preview := f.charts.Previews[len(f.charts.Previews)-1]
			assertStoreUnchanged(t, source, preview)
			if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
				t.Fatal(err)
			}
			assertStoreUnchanged(t, source, f.charts.Applies[len(f.charts.Applies)-1])
			assertStoreCompletion(t, f, m, target)
			assertNoRootGeneration(t, backend.Calls[before:])
		})
	}
}

func assertStoreUnchanged(t *testing.T, source, target installer.ChartRequest) {
	t.Helper()
	before := renderRequest(t, source)
	after := renderRequest(t, target)
	config := object(t, after, "ConfigMap", "oberth-store-config")["data"]
	if !reflect.DeepEqual(object(t, before, "ConfigMap", "oberth-store-config")["data"], config) {
		t.Fatal("supported upgrade changes the store configuration")
	}
	if strings.Contains(jsonOf(t, config), "disable_unauthed_generate_root_endpoints = false") {
		t.Fatal("store listener permanently enables root generation")
	}
	oldPod := object(t, before, "StatefulSet", "oberth-store")["spec"].(map[string]any)["template"]
	newPod := object(t, after, "StatefulSet", "oberth-store")["spec"].(map[string]any)["template"]
	if !reflect.DeepEqual(oldPod, newPod) {
		t.Fatal("supported upgrade changes the store Pod template")
	}
	annotations := newPod.(map[string]any)["metadata"].(map[string]any)["annotations"]
	if strings.Contains(jsonOf(t, annotations), "checksum") {
		t.Fatal("store Pod has a configuration checksum annotation")
	}
}

func renderRequest(t *testing.T, request installer.ChartRequest) []map[string]any {
	t.Helper()
	files, err := installer.Render(request.Chart, request.Values, request.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	return chartObjects(t, files)
}

func assertStoreCompletion(t *testing.T, f fixture, m installer.Maintenance, target installer.Release) {
	t.Helper()
	record := readUpgradeRecord(t, f)
	record.State = "pending"
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.dir, "rollback.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	applies := len(f.charts.Applies)
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil || len(f.charts.Applies) != applies {
		t.Fatal("ready completion failed or reapplied the chart", err)
	}
}

func assertNoRootGeneration(t *testing.T, calls []storefake.Call) {
	t.Helper()
	for _, call := range calls {
		if strings.HasPrefix(call.Path, "/sys/generate-root/") {
			t.Fatal("upgrade contacted root generation", call)
		}
	}
}
