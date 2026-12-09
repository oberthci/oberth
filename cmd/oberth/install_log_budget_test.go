package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestInstallAndUpgradeLogBudgetFlagReachesReview(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"install", "upgrade"} {
		for _, budget := range []int64{0, -1, 1 << 30} {
			t.Run(fmt.Sprintf("%s/%d", command, budget), func(t *testing.T) {
				checkLogBudgetReview(t, command, budget)
			})
		}
		flags := installationFlags(command)
		if choices := (installationRequest{flags: flags}).choices(); choices.Values != nil {
			t.Fatal("omitted budget became an override", command, choices)
		}
	}
}

func checkLogBudgetReview(t *testing.T, command string, budget int64) {
	t.Helper()
	flags := installationFlags(command)
	// Exercise both policy choices and the budget in flag.Visit order.
	archiveTestOK(t, flags.Parse([]string{"--logs-budget-bytes", fmt.Sprint(budget), "--egress-internet=false"}))
	choices := (installationRequest{name: command, flags: flags}).choices()
	logs, _ := choices.Values["logs"].(map[string]any)
	if logs["retention_budget_bytes"] != budget || choices.Values["policies"].(map[string]any)["internet"] != false {
		t.Fatal("CLI lost explicit choices", choices)
	}
	engine, charts := offlineInstallEngine(t, t.TempDir())
	release, err := installer.LocalRelease("../../charts/oberth")
	archiveTestOK(t, err)
	choices.Context = "chosen"
	plan, err := engine.Prepare(t.Context(), release, choices)
	if budget <= 0 {
		if err == nil || !strings.Contains(err.Error(), "Log retention budget must be positive.") || len(charts.Previews) != 0 {
			t.Fatal("invalid flag reached chart preview", err)
		}
		return
	}
	archiveTestOK(t, err)
	defer plan.Close()
	if !strings.Contains(strings.Join(plan.Review(), "\n"), "Log retention: 1073741824 bytes") {
		t.Fatal("budget absent from review", plan.Review())
	}
	if charts.Previews[0].Values["statusOrigins"].(map[string]any)["log retention budget bytes"] != "chosen" {
		t.Fatal("budget origin lost")
	}
}

func TestUpgradeKeepsLogBudgetUnlessFlagSupplied(t *testing.T) {
	t.Parallel()
	f := signedMaintenanceFixture(t)
	m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
	for i, selected := range []string{"1073741824", "", "2147483648"} {
		version := fmt.Sprintf("v0.30.%d", i+25)
		release, _ := signedInstallRelease(t, version)
		flags := installationFlags("upgrade")
		if selected != "" {
			archiveTestOK(t, flags.Parse([]string{"--logs-budget-bytes", selected}))
		}
		choices := (installationRequest{name: "upgrade", flags: flags}).choices()
		choices.Context = "chosen"
		plan, err := m.PlanUpgrade(t.Context(), release, choices, installer.UpgradeOptions{NoBackup: true})
		archiveTestOK(t, err)
		defer plan.Plan.Close()
		_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
		archiveTestOK(t, err)
		want := int64(1 << 30)
		if i == 2 {
			want = 2 << 30
		}
		got := f.charts.History.Latest.Values["logs"].(map[string]any)["retention_budget_bytes"]
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatal("upgrade lost explicit or saved budget", i, got, want)
		}
	}
}
