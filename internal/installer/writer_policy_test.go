package installer_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/secretstore"
	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
)

const previousWriterPolicy = `path "oberth/steps/*" { capabilities = ["create", "update", "delete"] }
path "auth/token/revoke-self" { capabilities = ["update"] }`

func writerUpgradeFixture(t *testing.T) (fixture, *storefake.Store, installer.Maintenance, installer.Release) {
	t.Helper()
	f, backend := storeEngine(t)
	apply(t, f, prepare(t, f))
	f.charts.History.Deployed.Version = "v0.30.21"
	runtime := f.charts.History.Deployed.Values["server"].(map[string]any)["runtime"].(map[string]any)
	runtime["admission_timeout_seconds"] = 30
	f.charts.History.Latest = f.charts.History.Deployed
	setInstalledMetadata(t, f, "local", 1)
	target := loadFixture(t, releaseFor(t, "v0.30.22", 1))
	source, options := backupFixture(t)
	m := installer.Maintenance{Engine: f.engine, Source: source, Options: options, ReleaseFiles: func(ctx context.Context, version string) (fs.FS, error) {
		return releaseFor(t, version, 1).files, ctx.Err()
	}, ActiveRuns: func(context.Context, string) (int, error) { return 0, nil }}
	return f, backend, m, target
}

func TestUpgradeReconcilesPreviousWriterPolicyAndRepeatsWithoutPolicyWrites(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"previous", "current", "drift"} {
		t.Run(mode, func(t *testing.T) {
			f, backend, m, target := writerUpgradeFixture(t)
			const policy = "/sys/policies/acl/oberth-writer"
			current := backend.Resources[policy]["policy"]
			want, writes := current, 0
			switch mode {
			case "previous":
				backend.Resources[policy]["policy"] = previousWriterPolicy
				writes = 1
			case "drift":
				want = previousWriterPolicy + "\n"
				backend.Resources[policy]["policy"] = want
			}
			before := len(backend.Calls)
			err := runWriterPolicyUpgrade(t, f, m, target)
			if mode == "drift" {
				assertWriterPolicyDrift(t, err)
			} else if err != nil {
				t.Fatal("upgrade did not reconcile the previous policy", err)
			}
			if backend.Resources[policy]["policy"] != want || writerPolicyWrites(backend.Calls[before:]) != writes || !backend.Revoked {
				t.Fatal("writer policy, writes or authority cleanup differ")
			}
			if mode != "drift" {
				before = len(backend.Calls)
				runCurrentWriterUpgrade(t, f, m, target)
				assertNoRootGeneration(t, backend.Calls[before:])
				if writerPolicyWrites(backend.Calls[before:]) != 0 {
					t.Fatal("second upgrade rewrote the current policy")
				}
			}
		})
	}
}

func runWriterPolicyUpgrade(t *testing.T, f fixture, m installer.Maintenance, target installer.Release) error {
	t.Helper()
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	if !strings.Contains(strings.Join(plan.Plan.Review(), "\n"), "Store writer policy: update exact v0.30.0 to v0.30.21 policy for presence checks; other drift refuses.") {
		t.Fatal("upgrade review omitted the policy update")
	}
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	return err
}

func assertWriterPolicyDrift(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "Secret store configuration differs from the reviewed policy.") {
		t.Fatal("unknown drift did not refuse", err)
	}
}

func writerPolicyWrites(calls []storefake.Call) int {
	writes := 0
	for _, call := range calls {
		if call.Method == "POST" && call.Path == "/sys/policies/acl/oberth-writer" {
			writes++
		}
	}
	return writes
}

func TestReadyUpgradeCompletionReconcilesWriterPolicy(t *testing.T) {
	t.Parallel()
	f, _, m, target := writerUpgradeFixture(t)
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	record := readUpgradeRecord(t, f)
	record.State = "pending"
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.dir, "rollback.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := secretstore.Config{Mount: "oberth", AuthMount: "kubernetes", WriterRole: "oberth-writer", StepRole: "oberth-step", ServerNamespace: "oberth", PipelineNamespace: "oberth-runs", ServerAccount: "oberth", Audience: "oberth-store"}
	client, closeStore, err := f.engine.OpenStore(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	defer client.Close()
	if _, err = client.JSON(t.Context(), secretstore.Request{Method: "POST", Path: "/sys/policies/acl/oberth-writer", Token: []byte("operator"), Body: map[string]any{"policy": previousWriterPolicy}}, nil); err != nil {
		t.Fatal(err)
	}
	applies := len(f.charts.Applies)
	complete, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer complete.Plan.Close()
	if !strings.Contains(strings.Join(complete.Plan.Review(), "\n"), "Store writer policy: update exact v0.30.0 to v0.30.21") {
		t.Fatal("completion hid the writer policy update")
	}
	if _, err = m.Upgrade(t.Context(), complete, complete.Plan.Digest(), nil); err != nil || len(f.charts.Applies) != applies {
		t.Fatal("completion failed or reapplied the chart", err)
	}
	if err = client.Check(t.Context(), []byte("operator"), cfg); err != nil {
		t.Fatal("completed upgrade left policy drift", err)
	}
}
