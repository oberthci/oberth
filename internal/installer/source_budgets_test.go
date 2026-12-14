package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"helm.sh/helm/v3/pkg/chart/loader"
)

type sourceSizing struct {
	ConcurrentRuns int `json:"concurrent_runs"`
}

func TestChartSourceSizingReachesRuntime(t *testing.T) {
	for _, runs := range []int{4, 30, 100} {
		objects := rendered(t, map[string]any{"sourceDelivery": map[string]any{"concurrentRuns": runs}})
		cm := object(t, objects, "ConfigMap", "oberth-server")["data"].(map[string]any)
		var config struct {
			Runtime struct {
				SourceDelivery sourceSizing `json:"source_delivery"`
			} `json:"runtime"`
		}
		if err := json.Unmarshal([]byte(cm["server.json"].(string)), &config); err != nil {
			t.Fatal(err)
		}
		if config.Runtime.SourceDelivery.ConcurrentRuns != runs {
			t.Fatal("chart lost source sizing", config)
		}
	}
}

func TestChartRejectsInvalidSourceSizing(t *testing.T) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{nil, 0, "30", map[string]any{"concurrentRuns": 0}, map[string]any{"concurrentRuns": 101}, map[string]any{"concurrentRuns": 30, "exports": 1}} {
		if _, err := installer.Render(ch, map[string]any{"sourceDelivery": value}, "oberth"); err == nil {
			t.Fatal("chart accepted invalid sizing", value)
		}
	}
}

func TestSourceSizingReviewUsesOneRowAndSurvivesUpgrade(t *testing.T) {
	f := setup(t)
	f.choices.Values = map[string]any{"storage": map[string]any{"size": "24Gi"}}
	baseline := prepare(t, f).Review()
	for _, runs := range []int{30, 100} {
		f.choices.SourceConcurrentRuns = new(runs)
		p := prepare(t, f)
		if len(p.Review()) != len(baseline)+1 {
			t.Fatal("source settings expanded Review", p.Review())
		}
		requireSourceRow(t, p.Review(), 1)
	}
	apply(t, f, prepare(t, f))
	f.choices = installer.Choices{Context: "test"}
	p := prepare(t, f)
	requireSourceRow(t, p.Review(), 1)
	if !strings.Contains(strings.Join(p.Review(), "\n"), "100 runs; build/archive/transfer/auth/wait=7/21/14/114/16") {
		t.Fatal("upgrade lost sized limits", p.Review())
	}
	f.choices.SourceConcurrentRuns = new(4)
	p = prepare(t, f)
	requireSourceRow(t, p.Review(), 1)
	if !strings.Contains(strings.Join(p.Review(), "\n"), "100 -> 4 runs") {
		t.Fatal("reset hidden", p.Review())
	}
}

func requireSourceRow(t *testing.T, rows []string, want int) {
	t.Helper()
	count := 0
	for _, row := range rows {
		if strings.HasPrefix(row, "Source delivery:") {
			count++
			if len(row) > 80 {
				t.Fatal("source Review wraps", row)
			}
		}
	}
	if count != want {
		t.Fatal("source Review row count", count, want)
	}
}

func TestInstallerRefusesInvalidSourceSizingBeforePreview(t *testing.T) {
	for _, values := range []map[string]any{{"concurrentRuns": 0}, {"concurrentRuns": 101}, {"concurrentRuns": 30, "transfers": 1}, {"concurrentRuns": 1.5}} {
		f := setup(t)
		f.choices.Values = map[string]any{"sourceDelivery": values}
		_, err := f.engine.Prepare(t.Context(), f.release, f.choices)
		var problem *installer.Problem
		if !errors.As(err, &problem) || problem.Code != "source-delivery" || len(problem.Reason) > 40 || len(problem.Remedy) > 120 || len(f.charts.Previews) != 0 {
			t.Fatal("invalid sizing reached Preview", err)
		}
	}
}

func TestChartSizingKeepsServerResourceEnvelope(t *testing.T) {
	values, err := installer.ResourceChoices(`{"server":{"requests":{"cpu":"250m","memory":"1Gi"},"limits":{"cpu":"2","memory":"3Gi"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	values["sourceDelivery"] = map[string]any{"concurrentRuns": 100}
	server := serverDeployment(t, rendered(t, values)).Spec.Template.Spec.Containers[0]
	if server.Resources.Requests.Cpu().String() != "250m" || server.Resources.Requests.Memory().String() != "1Gi" || server.Resources.Limits.Cpu().String() != "2" || server.Resources.Limits.Memory().String() != "3Gi" {
		t.Fatal("sizing changed native server resources", server.Resources)
	}
	if len(serverDeployment(t, rendered(t, nil)).Spec.Template.Spec.Containers[0].Resources.Limits) != 0 {
		t.Fatal("qualification profile changed default resources")
	}
}

func TestSourceSizingRefusesChartsWithoutTheSetting(t *testing.T) {
	f := setup(t)
	delete(installer.ReleaseChartForTest(f.release).Values, "sourceDelivery")
	f.choices.SourceConcurrentRuns = new(30)
	_, err := f.engine.Prepare(t.Context(), f.release, f.choices)
	var problem *installer.Problem
	if !errors.As(err, &problem) || problem.Code != "source-delivery-chart" || len(f.charts.Previews) != 0 {
		t.Fatal("chart silently dropped source sizing", err)
	}
}

func TestCompletionRefusesSourceSizingChanges(t *testing.T) {
	t.Parallel()
	// Choice checks stay serial: they probe one pending upgrade before its completion.
	f, m, target := pendingWithOlderBackups(t)
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	for _, c := range []installer.Choices{
		{Context: f.choices.Context, SourceConcurrentRuns: new(30)},
		{Context: f.choices.Context, Values: map[string]any{"sourceDelivery": map[string]any{"concurrentRuns": 100}, "storage": map[string]any{"size": "24Gi"}}},
	} {
		_, err := m.PlanUpgrade(t.Context(), target, c, installer.UpgradeOptions{})
		var problem *installer.Problem
		if !errors.As(err, &problem) || problem.Code != "source-delivery-completion" || len(problem.Reason) > 40 || len(problem.Remedy) > 120 {
			t.Fatal("completion would drop changed sizing", err)
		}
	}
	complete, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal("unchanged completion refused", err)
	}
	complete.Plan.Close()
}

func TestSignedUpgradeAndRollbackKeepSourceSizing(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.choices.SourceConcurrentRuns = new(30)
	f.choices.Values = map[string]any{"storage": map[string]any{"size": "24Gi"}}
	apply(t, f, prepare(t, f))
	m := upgradeFixtureAfter(t, &f)
	p, err := m.PlanUpgrade(t.Context(), f.release, installer.Choices{Context: "test", SourceConcurrentRuns: new(100)}, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	requireSourceRow(t, p.Plan.Review(), 1)
	if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	applied := f.charts.Applies[len(f.charts.Applies)-1].Values["sourceDelivery"]
	if jsonOf(t, applied) != `{"concurrentRuns":100}` {
		t.Fatal("signed upgrade lost sizing", applied)
	}
	if err = m.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	applied = f.charts.Applies[len(f.charts.Applies)-1].Values["sourceDelivery"]
	if jsonOf(t, applied) != `{"concurrentRuns":30}` {
		t.Fatal("rollback lost source sizing", applied)
	}
}
