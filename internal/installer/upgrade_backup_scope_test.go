package installer_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestUpgradeBackupScopeDefaultsAndHistoryOption(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(map[bool]string{false: "essential", true: "history"}[history], func(t *testing.T) {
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
				return source.Snapshot(ctx, o, out)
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
			if _, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatal("pre-upgrade snapshot count", calls)
			}
		})
	}
}
