package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestUpgradeCarriesLiveHoldsBeforeReviewAndApply(t *testing.T) {
	for _, count := range []int{0, 2} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f, m := maintenanceFixture(t)
			holds := count
			m.LiveHolds = func(context.Context) (installer.HoldSummary, error) {
				return installer.HoldSummary{Count: holds}, nil
			}
			plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
			if err != nil {
				t.Fatal("live holds blocked upgrade review", err)
			}
			defer plan.Plan.Close()
			text := strings.Join(plan.Plan.Review(), "\n")
			for _, want := range []string{fmt.Sprintf("Live holds: %d; kept in their Pods.", count), "Hold clocks continue during server downtime; deadlines are not extended."} {
				if !strings.Contains(text, want) {
					t.Fatal("review lost carry facts", text, want)
				}
			}
			holds++ // Apply reports its fresh count, including a hold offered after review.
			result, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
			if err != nil {
				t.Fatal("live holds blocked upgrade apply", err)
			}
			raw, err := json.Marshal(result)
			if err != nil || !strings.Contains(string(raw), fmt.Sprintf(`"carried_holds":%d`, holds)) {
				t.Fatal("upgrade did not report its carried holds", string(raw), err)
			}
		})
	}
}

func TestUpgradeHoldReadFailureStopsBeforeWrites(t *testing.T) {
	f, m := maintenanceFixture(t)
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	fault := errors.New("hold read failed")
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) { return installer.HoldSummary{}, fault }
	before, applies := directoryBytes(t, f.dir), len(f.charts.Applies)
	if _, err = m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{}); !errors.Is(err, fault) {
		t.Fatal(err)
	}
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); !errors.Is(err, fault) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || applies != len(f.charts.Applies) {
		t.Fatal("failed hold read wrote state")
	}
}

func TestUpgradeRepairAndCompletionCarryHolds(t *testing.T) {
	f, m := maintenanceFixture(t)
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) { return installer.HoldSummary{Count: 2}, nil }
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	endpoint := f.engine.CheckEndpoint
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return errors.New("startup refused") }
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err == nil {
		t.Fatal("upgrade did not stop")
	}
	repair, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer repair.Plan.Close()
	if !strings.Contains(strings.Join(repair.Plan.Review(), "\n"), "Repair:") {
		t.Fatal("repair was not reviewed")
	}
	f.engine.CheckEndpoint = endpoint
	result, err := m.Upgrade(t.Context(), repair, repair.Plan.Digest(), nil)
	if err != nil || result.CarriedHolds != 2 {
		t.Fatal("repair failed to carry holds", result, err)
	}
	complete, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer complete.Plan.Close()
	if !strings.Contains(strings.Join(complete.Plan.Review(), "\n"), "Live holds: 2; kept in their Pods.") {
		t.Fatal(complete.Plan.Review())
	}
	applies := len(f.charts.Applies)
	result, err = m.Upgrade(t.Context(), complete, complete.Plan.Digest(), nil)
	if err != nil || result.CarriedHolds != 2 || len(f.charts.Applies) != applies {
		t.Fatal("completion reapplied or lost holds", result, err)
	}
}

func assertLiveHoldsRefusal(t *testing.T, err error) {
	t.Helper()
	var p *installer.Problem
	if !errors.As(err, &p) || p.Reason != "holds are live" || !strings.Contains(p.Detail, "2") || !strings.Contains(p.Detail, "release or wait for holds to expire") {
		t.Fatal("upgrade lost live hold refusal", err)
	}
}
