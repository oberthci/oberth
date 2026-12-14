package installer_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestUpgradeBackupScopeDefaultsAndHistoryOption(t *testing.T) {
	t.Parallel()
	for _, history := range []bool{false, true} {
		t.Run(map[bool]string{false: "essential", true: "history"}[history], func(t *testing.T) {
			t.Parallel()
			f, m := maintenanceFixture(t)
			// A previous history selection must not change this upgrade's default.
			m.Options.WithHistory = true
			source := m.Source
			calls := 0
			m.Source = snapshotFunc(func(ctx context.Context, o stateport.Options, out io.Writer) (stateport.BackupReport, error) {
				calls++
				if o.WithHistory != history {
					t.Fatal("wrong pre-upgrade scope", o)
				}
				report, err := source.Snapshot(ctx, o, out)
				report.Essential = !history
				return report, err
			})
			plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{WithHistory: history})
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Plan.Close()
			scope := stateport.Options{WithHistory: history}.BackupScope()
			if !strings.Contains(strings.Join(plan.Plan.Review(), "\n"), "Backup scope: "+scope) {
				t.Fatal("review hid scope")
			}
			result, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
			if err != nil || result.BackupScope != scope {
				t.Fatal("apply hid backup scope", result.BackupScope, err)
			}
			if calls != 1 {
				t.Fatal("pre-upgrade snapshot count", calls)
			}
		})
	}
}

func TestUpgradeFailureNamesActualBackupScope(t *testing.T) {
	t.Parallel()
	for _, schema := range []int{1, 2} {
		for _, essential := range []bool{false, true} {
			t.Run(fmt.Sprintf("schema%d/essential%t", schema, essential), func(t *testing.T) {
				t.Parallel()
				checkUpgradeFailureScope(t, schema, essential)
			})
		}
	}
}

func checkUpgradeFailureScope(t *testing.T, schema int, essential bool) {
	t.Helper()
	f, m := maintenanceFixture(t)
	source := m.Source
	m.Source = snapshotFunc(func(ctx context.Context, o stateport.Options, out io.Writer) (stateport.BackupReport, error) {
		report, err := source.Snapshot(ctx, o, out)
		report.Essential = essential
		return report, err
	})
	target := loadFixture(t, releaseFor(t, "v0.30.25", schema))
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Checking {
			return errors.New("startup refused")
		}
		return nil
	})
	plan.Plan.Close()
	var refusal *installer.Problem
	scope := (stateport.BackupReport{Essential: essential}).BackupScope()
	if !errors.As(err, &refusal) {
		t.Fatal("failure hid actual scope", scope, err)
	}
	if schema == 1 && strings.Count(refusal.Detail, "Backup scope: "+scope+"\n") != 1 {
		t.Fatal("failure hid actual scope", scope, refusal.Detail)
	}
	if schema == 2 {
		if strings.Contains(refusal.Detail, "Backup scope:") {
			t.Fatal("recovery repeats the scope description", refusal.Detail)
		}
		want := "loses all history after the backup"
		unwanted := "Essential pre-backup:"
		if essential {
			want = "Essential pre-backup: no run history; later changes lost."
			unwanted = "loses all history after the backup"
		}
		if !strings.Contains(refusal.Detail, want) || strings.Contains(refusal.Detail, unwanted) {
			t.Fatal("wrong recovery loss description", refusal.Detail)
		}
	}
}

func TestUpgradeResultNamesOlderServerFullScope(t *testing.T) {
	f, m := maintenanceFixture(t)
	// This source returns full regardless of the essential default request.
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	result, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	if err != nil || result.BackupScope != "history" {
		t.Fatal("apply mislabeled older server archive", result.BackupScope, err)
	}
}
