package installer_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestUpgradeMigratesPreviousAdmissionTimeoutDefault(t *testing.T) {
	t.Parallel()
	f, m := maintenanceFromFixture(t, externalStoreSetup(t))
	f.charts.History.Deployed.Version = "v0.30.21"
	runtime := f.charts.History.Deployed.Values["server"].(map[string]any)["runtime"].(map[string]any)
	runtime["admission_timeout_seconds"] = 30
	f.charts.History.Latest = f.charts.History.Deployed
	target := loadFixture(t, releaseFor(t, "v0.30.22", 1))
	// No value override or install-setting flag accompanies this upgrade.
	choices := installer.Choices{Context: f.choices.Context}
	plan, err := m.PlanUpgrade(t.Context(), target, choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal("no-flag upgrade refused old admission default", err)
	}
	defer plan.Plan.Close()
	if runtime["admission_timeout_seconds"] != 30 {
		t.Fatal("review rewrote the saved source values")
	}
	result, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	if err != nil || result.Upgrade.From != "v0.30.21" || result.Upgrade.To != "v0.30.22" {
		t.Fatal("no-flag upgrade did not complete the release transition", result.Upgrade, err)
	}
	request := f.charts.Applies[len(f.charts.Applies)-1]
	values := request.Values["server"].(map[string]any)["runtime"].(map[string]any)
	if jsonOf(t, values["admission_timeout_seconds"]) != "40" {
		t.Fatal("upgrade kept the old admission default", values["admission_timeout_seconds"])
	}
	files, err := installer.Render(request.Chart, request.Values, request.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	server := serverJSON(t, chartObjects(t, files))
	if server["runtime"].(map[string]any)["admission_timeout_seconds"] != float64(40) {
		t.Fatal("upgraded server configuration did not use 40 seconds")
	}
}

func TestUpgradeRefusesExplicitAdmissionTimeoutBelowMinimum(t *testing.T) {
	t.Parallel()
	f, m := maintenanceFromFixture(t, externalStoreSetup(t))
	f.charts.History.Deployed.Version = "v0.30.21"
	f.charts.History.Latest = f.charts.History.Deployed
	target := loadFixture(t, releaseFor(t, "v0.30.22", 1))
	applies := len(f.charts.Applies)
	for _, seconds := range []int{0, 29, 30, 39} {
		choices := installer.Choices{Context: f.choices.Context, Values: map[string]any{"server": map[string]any{"runtime": map[string]any{"admission_timeout_seconds": seconds}}}}
		plan, err := m.PlanUpgrade(t.Context(), target, choices, installer.UpgradeOptions{})
		if plan != nil {
			plan.Plan.Close()
		}
		var refusal *installer.Problem
		if !errors.As(err, &refusal) || refusal.Code != "choices" || refusal.Reason != "An installation setting is unsupported." || refusal.Remedy != "Use the documented install flags; generated chart inputs cannot be overridden." {
			t.Fatal("explicit admission override lost its existing refusal", seconds, err)
		}
		if len(refusal.Reason) > 40 || len(refusal.Remedy) > 120 || len(f.charts.Applies) != applies {
			t.Fatal("explicit admission override exceeded message bounds or applied changes", seconds)
		}
	}
}

func TestChartRefusesExplicitAdmissionTimeoutBelowMinimum(t *testing.T) {
	t.Parallel()
	for _, seconds := range []int{0, 29, 30, 39} {
		values := map[string]any{"server": map[string]any{"runtime": map[string]any{"admission_timeout_seconds": seconds}}}
		err := compositionRenderError(t, values)
		if err == nil || !strings.Contains(err.Error(), "admission_timeout_seconds") || !strings.Contains(err.Error(), "want 40") {
			t.Fatal("chart accepted an explicit admission timeout below 40", seconds, err)
		}
	}
}
