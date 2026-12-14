package installer_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRVRepeatedTargetRepairPhaseAndKeyRecovery(t *testing.T) {
	t.Parallel()
	for _, phase := range []installer.Phase{installer.Checking, installer.Creating, installer.Saving, installer.Installing, installer.Endpoint, installer.Installed} {
		t.Run(string(phase), func(t *testing.T) {
			t.Parallel()
			f, m := rollbackTargetFixture(t)
			f.engine.GitHelper = func(context.Context, installer.Profile) ([]string, bool) { return nil, true }
			endpoint := f.engine.CheckEndpoint
			f.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
				assertAdministratorProfileSecret(ctx, t, f, p)
				return endpoint(ctx, p)
			}
			f.choices.Values = map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "4"}}}
			p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), func(at installer.Phase) error {
				if at == phase {
					return context.Canceled
				}
				return nil
			})
			p.Plan.Close()
			if !errors.Is(err, context.Canceled) {
				t.Fatal("cut not reached", err)
			}
			upgradeTarget(t, f, m, f.release)
			if err := m.Rollback(t.Context()); err != nil {
				t.Fatal("rollback after repaired target", err)
			}
			if f.charts.History.Latest.Version != "v0.30.24" {
				t.Fatal("lost original source")
			}
			assertAdministratorProfileSecret(t.Context(), t, f, savedRotationProfile(t, f))
		})
	}
}

func TestRVRepeatedTargetChangedPortRollbackUsesRestoredEndpoint(t *testing.T) {
	t.Parallel()
	for _, interrupted := range []bool{false, true} {
		name := "complete"
		if interrupted {
			name = "interrupted before readiness"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repeatedTargetEndpoint(t, interrupted)
		})
	}
}

func repeatedTargetEndpoint(t *testing.T, interrupted bool) {
	t.Helper()
	f, m := rollbackTargetFixture(t)
	original := savedRotationProfile(t, f)
	f.engine.GitHelper = func(context.Context, installer.Profile) ([]string, bool) { return nil, true }
	f.choices.HTTPSNodePort = 31443
	f.choices.URL = "https://server.example:31443"
	f.choices.SSHNodePort, f.choices.SSHPort = 31022, 31022
	upgradeTarget(t, f, m, f.release)
	current := savedRotationProfile(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	endpoint := f.engine.CheckEndpoint
	wrongEndpoint, stop := false, interrupted
	f.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		ports := f.charts.History.Latest.Values["nodePorts"].(map[string]any)
		public := f.charts.History.Latest.Values["server"].(map[string]any)["public"].(map[string]any)
		if jsonOf(t, ports["https"]) != jsonOf(t, p.HTTPSNodePort) || public["url"] != p.ServerURL {
			wrongEndpoint = true
			cancel()
			return errors.New("profile still points at the replaced HTTPS node port")
		}
		if stop {
			stop = false
			cancel()
			return context.Canceled
		}
		return endpoint(ctx, p)
	}
	err := m.Rollback(ctx)
	if wrongEndpoint {
		t.Fatal("rollback probed the replaced endpoint", err)
	}
	if interrupted {
		if !errors.Is(err, context.Canceled) || m.RollbackFinished() {
			t.Fatal("rollback did not stop before readiness", err)
		}
		if savedRotationProfile(t, f).ServerURL != current.ServerURL {
			t.Fatal("unready rollback published its endpoint")
		}
		err = m.Rollback(t.Context())
	}
	if err != nil {
		t.Fatal("restored source cannot become ready through the saved profile", err)
	}
	assertRestoredEndpoint(t, original, savedRotationProfile(t, f))
	if savedRotationProfile(t, f).AdminKey != current.AdminKey {
		t.Fatal("rollback replaced its working administrator")
	}
	assertAdministratorProfileSecret(t.Context(), t, f, savedRotationProfile(t, f))
}

func assertRestoredEndpoint(t *testing.T, original, restored installer.Profile) {
	t.Helper()
	if restored.ServerURL != original.ServerURL || restored.MCPURL != original.MCPURL || restored.SSHURL != original.SSHURL || restored.HTTPSNodePort != original.HTTPSNodePort || restored.SSHNodePort != original.SSHNodePort || restored.HTTPSServicePort != original.HTTPSServicePort || restored.KnownHosts != original.KnownHosts {
		t.Fatal("completed rollback retained endpoint settings from the replaced release")
	}
	if _, err := os.Stat(restored.KnownHosts); err != nil {
		t.Fatal("restored SSH endpoint lost its host key file", err)
	}
}
