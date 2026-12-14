package installer_test

import (
	"context"
	"github.com/oberthci/oberth/internal/installer"
	"os"
	"testing"
)

func TestRollbackRetiresPreviousAdministratorAfterCompletion(t *testing.T) {
	t.Parallel()
	for _, repaired := range []bool{true, false} {
		t.Run(map[bool]string{true: "helper repaired", false: "helper unavailable"}[repaired], func(t *testing.T) {
			t.Parallel()
			f, m := interruptedPreChartRollback(t)
			staged := savedRotationProfile(t, f)
			if staged.PreviousAdminKey == "" {
				t.Fatal("fixture did not retain predecessor")
			}
			f.engine.GitHelper = func(context.Context, installer.Profile) ([]string, bool) { return nil, repaired }
			if err := m.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			checkPredecessorKey(t, staged.PreviousAdminKey, repaired)
			after := savedRotationProfile(t, f)
			if after.AdminKey != staged.AdminKey || after.BootstrapPending || !m.RollbackFinished() {
				t.Fatal("rollback lost its active identity or completion")
			}
			if err := m.Rollback(t.Context()); err != nil {
				t.Fatal("completed rollback cannot repeat", err)
			}
		})
	}
}

func checkPredecessorKey(t *testing.T, path string, repaired bool) {
	t.Helper()
	_, err := os.Stat(path)
	if repaired && !os.IsNotExist(err) {
		t.Fatal("successful rollback retained the retired private key")
	}
	if !repaired && err != nil {
		t.Fatal("unrepaired helper lost its credential")
	}
}
