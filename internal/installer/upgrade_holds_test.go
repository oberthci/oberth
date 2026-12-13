package installer_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestUpgradeRefusesLiveHoldsBeforeReviewOrApply(t *testing.T) {
	f, m := maintenanceFixture(t)
	count := 0
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) { return installer.HoldSummary{Count: count}, nil }
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	count = 2
	before, err := os.ReadDir(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	applies := len(f.charts.Applies)
	for _, apply := range []bool{false, true} {
		if apply {
			_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
		} else {
			_, err = m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
		}
		assertLiveHoldsRefusal(t, err)
	}
	after, err := os.ReadDir(f.dir)
	if err != nil || len(before) != len(after) || len(f.charts.Applies) != applies {
		t.Fatal("refused upgrade wrote state", err)
	}
	count = 0
	if _, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal("drained holds still refuse upgrade", err)
	}
}

func assertLiveHoldsRefusal(t *testing.T, err error) {
	t.Helper()
	var p *installer.Problem
	if !errors.As(err, &p) || p.Reason != "holds are live" || !strings.Contains(p.Detail, "2") || !strings.Contains(p.Detail, "release or wait for holds to expire") {
		t.Fatal("upgrade lost live hold refusal", err)
	}
}
