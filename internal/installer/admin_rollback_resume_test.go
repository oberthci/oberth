package installer_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRV1InterruptedPreChartRollbackResumes(t *testing.T) {
	t.Parallel()
	f, m := interruptedPreChartRollback(t)
	revision := f.charts.History.Latest.Number
	if revision != readUpgradeRecord(t, f).TargetRevision {
		t.Fatal("fixture did not consume the reserved target revision")
	}
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal("interrupted pre-chart rollback cannot resume its own source revision", err)
	}
	if f.charts.History.Latest.Number != revision || readUpgradeRecord(t, f).State != "done" {
		t.Fatal("resume reapplied source chart or left rollback pending")
	}
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal("completed pre-chart rollback cannot be repeated", err)
	}
	review, err := m.RollbackReview()
	if err != nil || !strings.Contains(strings.Join(review, "\n"), "If interrupted, rerun oberth rollback --release-dir <verified-source-dir> --yes with the same profile.") {
		t.Fatal("rollback review omits the interrupted recovery procedure", err)
	}
}

func interruptedPreChartRollback(t *testing.T) (fixture, installer.Maintenance) {
	t.Helper()
	f, m := maintenanceFixture(t)
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Installing {
			return errors.New("interrupted before target chart")
		}
		return nil
	})
	if err == nil {
		t.Fatal("fixture did not interrupt before chart")
	}
	f.engine.Charts = canceledRevert{f.charts}
	if err = m.Rollback(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatal("rollback fixture did not interrupt after source chart apply", err)
	}
	f.engine.Charts = f.charts
	return f, m
}

func TestInterruptedPreChartRollbackCanRepairUpgrade(t *testing.T) {
	t.Parallel()
	f, m := interruptedPreChartRollback(t)
	revision := f.charts.History.Latest.Number
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal("upgrade cannot repair its own source rollback", err)
	}
	defer plan.Plan.Close()
	if !strings.Contains(strings.Join(plan.Plan.Review(), "\n"), "Repair:") {
		t.Fatal("upgrade did not review interrupted rollback repair")
	}
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal("upgrade failed after repairing the interrupted rollback", err)
	}
	if f.charts.History.Latest.Number != revision+1 || readUpgradeRecord(t, f).State != "completed" {
		t.Fatal("repair replayed the source chart or failed to complete upgrade")
	}
}

func TestInterruptedPreChartRollbackRefusesUnrelatedRevisions(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"foreign", "missing ID", "other ID", "other version", "before target"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, m := interruptedPreChartRollback(t)
			switch name {
			case "foreign":
				f.charts.History.Latest.Kind = "foreign"
			case "missing ID":
				f.charts.History.Latest.RollbackID = ""
			case "other ID":
				f.charts.History.Latest.RollbackID += "other"
			case "other version":
				f.charts.History.Latest.Version = "v0.30.23"
			case "before target":
				f.charts.History.Latest.Number = 0
			}
			assertUnrelatedRollbackRefused(t, f, m)
		})
	}
}

func assertUnrelatedRollbackRefused(t *testing.T, f fixture, m installer.Maintenance) {
	t.Helper()
	before := directoryBytes(t, f.dir)
	applies := len(f.charts.Applies)
	f.client.ClearActions()
	if err := m.Rollback(t.Context()); err == nil {
		t.Fatal("rollback accepted an unrelated source revision")
	}
	if p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true}); err == nil {
		p.Plan.Close()
		t.Fatal("upgrade accepted an unrelated source revision")
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || len(f.charts.Applies) != applies {
		t.Fatal("lineage refusal changed local state or chart")
	}
	for _, action := range f.client.Actions() {
		if !readOnly(action) {
			t.Fatal("lineage refusal wrote cluster state")
		}
	}
}
