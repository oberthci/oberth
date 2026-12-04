package installer_test

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestUpgradeChecksDelegatedGrantDowngrade(t *testing.T) {
	for _, tc := range []struct {
		name, current, target string
		revoked               bool
		code                  string
		reads                 int
	}{
		{"live delegations", "v0.30.28", "v0.30.27", false, "authority-downgrade", 1},
		{"only revoked delegations", "v0.30.28", "v0.30.27", true, "", 1},
		{"upgrade", "v0.30.28", "v0.30.29", false, "", 0},
		{"same version", "v0.30.28", "v0.30.28", false, "", 0},
		{"supported target", "v0.30.29", "v0.30.28-rc1", false, "", 0},
		{"older target", "v0.30.28", "v0.30.26", true, "", 1},
		{"older current", "v0.30.27", "v0.30.26", false, "", 0},
		{"delegation prerelease", "v0.30.28-rc1", "v0.30.27", false, "authority-downgrade", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, m := delegationDowngradeFixture(t, tc.current)
			target := loadFixture(t, releaseFor(t, tc.target, 1))
			reads := 0
			m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) {
				reads++
				return []stateport.GrantChange{
					{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/a", Path: "release-bot", Revoke: tc.revoked},
					{Kind: stateport.GrantReleaseIdentity, Repository: "origin/team/b", Path: "identity-bot", Revoke: tc.revoked},
					{Kind: stateport.GrantPVC, Repository: "origin/team/a", Path: "cache"},
				}, nil
			}
			before := directoryBytes(t, f.dir)
			applies := len(f.charts.Applies)
			plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
			if plan != nil {
				defer plan.Plan.Close()
			}
			if reads != tc.reads {
				t.Fatal("unexpected live grant reads", reads)
			}
			if tc.code == "" {
				applyGrantCompatibleUpgrade(t, m, plan, err)
				return
			}
			assertGrantDowngrade(t, err)
			if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || applies != len(f.charts.Applies) {
				t.Fatal("refused downgrade wrote state")
			}
		})
	}
}

func applyGrantCompatibleUpgrade(t *testing.T, m installer.Maintenance, plan *installer.UpgradePlan, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal("compatible grants prevented apply", err)
	}
}

func delegationDowngradeFixture(t *testing.T, current string) (fixture, installer.Maintenance) {
	t.Helper()
	f, m := maintenanceFixture(t)
	f.charts.History.Deployed.Version = current
	f.charts.History.Latest = f.charts.History.Deployed
	return f, m
}

func assertGrantDowngrade(t *testing.T, err error) {
	t.Helper()
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Code != "authority-downgrade" || len(refusal.Reason) > 40 {
		t.Fatal("wrong delegated grant refusal", err)
	}
	for _, command := range []string{
		"oberth access revoke --kind 'release-rerun' --repo 'origin/team/a' --identity 'release-bot'",
		"oberth access revoke --kind 'release-identity' --repo 'origin/team/b' --identity 'identity-bot'",
	} {
		if !strings.Contains(refusal.Detail, command) {
			t.Fatal("missing exact revoke command", refusal.Detail)
		}
	}
}

func TestDowngradeRechecksDelegationsBeforeWrites(t *testing.T) {
	f, m := delegationDowngradeFixture(t, "v0.30.28")
	target := loadFixture(t, releaseFor(t, "v0.30.27", 1))
	var grants []stateport.GrantChange
	m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) { return grants, nil }
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	grants = []stateport.GrantChange{{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/a", Path: "bot"}}
	before := directoryBytes(t, f.dir)
	applies := len(f.charts.Applies)
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Code != "authority-downgrade" {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || applies != len(f.charts.Applies) {
		t.Fatal("late delegation changed state")
	}
}

func TestDowngradeRefusesUnavailableGrantFacts(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(boolText(missing), func(t *testing.T) {
			f, m := delegationDowngradeFixture(t, "v0.30.28")
			m.AuthorityGrants = nil
			if !missing {
				m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) { return nil, errors.New("offline") }
			}
			target := loadFixture(t, releaseFor(t, "v0.30.27", 1))
			plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
			if plan != nil {
				plan.Plan.Close()
			}
			var refusal *installer.Problem
			want := "authority-read"
			if missing {
				want = "wiring"
			}
			if !errors.As(err, &refusal) || refusal.Code != want {
				t.Fatal("unreadable grants allowed downgrade", err)
			}
		})
	}
}

func grantRollbackFixture(t *testing.T, current string) (fixture, installer.Maintenance) {
	t.Helper()
	f, m := delegationDowngradeFixture(t, "v0.30.26")
	target := loadFixture(t, releaseFor(t, current, 1))
	plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
	if plan != nil {
		defer plan.Plan.Close()
	}
	applyGrantCompatibleUpgrade(t, m, plan, err)
	return f, m
}

func TestRollbackChecksDelegatedGrantDowngrade(t *testing.T) {
	for _, current := range []string{"v0.30.28", "v0.30.28-rc1"} {
		t.Run(current, func(t *testing.T) {
			f, m := grantRollbackFixture(t, current)
			reads := 0
			m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) {
				reads++
				return []stateport.GrantChange{
					{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/a", Path: "release-bot"},
					{Kind: stateport.GrantReleaseIdentity, Repository: "origin/team/b", Path: "identity-bot"},
				}, nil
			}
			assertRollbackGrantRefusal(t, f, m, "authority-downgrade")
			if reads != 1 {
				t.Fatal("rollback did not check grants before planning", reads)
			}
		})
	}
}

func TestRollbackRechecksDelegationsBeforeWrites(t *testing.T) {
	f, m := grantRollbackFixture(t, "v0.30.28")
	var grants []stateport.GrantChange
	reads := 0
	m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) {
		reads++
		return grants, nil
	}
	files := m.ReleaseFiles
	m.ReleaseFiles = func(ctx context.Context, version string) (fs.FS, error) {
		if reads != 1 {
			t.Fatal("rollback did not check grants before loading the release", reads)
		}
		grants = []stateport.GrantChange{
			{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/a", Path: "release-bot"},
			{Kind: stateport.GrantReleaseIdentity, Repository: "origin/team/b", Path: "identity-bot"},
		}
		return files(ctx, version)
	}
	assertRollbackGrantRefusal(t, f, m, "authority-downgrade")
	if reads != 2 {
		t.Fatal("rollback did not recheck grants before writes", reads)
	}
}

func assertRollbackGrantRefusal(t *testing.T, f fixture, m installer.Maintenance, code string) {
	t.Helper()
	before := directoryBytes(t, f.dir)
	history := f.charts.History
	applies := len(f.charts.Applies)
	f.client.ClearActions()
	f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error {
		t.Fatal("refused rollback released finalizers")
		return nil
	}
	err := m.Rollback(t.Context())
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatal("wrong rollback grant refusal", err)
	}
	if code == "authority-downgrade" {
		assertGrantDowngrade(t, err)
	}
	if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || applies != len(f.charts.Applies) || !reflect.DeepEqual(history, f.charts.History) {
		t.Fatal("refused rollback wrote local state or chart")
	}
	for _, action := range f.client.Actions() {
		if !readOnly(action) {
			t.Fatal("refused rollback wrote cluster state")
		}
	}
}

func TestRollbackAllowsRevokedDelegations(t *testing.T) {
	f, m := grantRollbackFixture(t, "v0.30.28")
	reads := 0
	m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) {
		reads++
		return []stateport.GrantChange{
			{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/a", Path: "bot", Revoke: true},
			{Kind: stateport.GrantReleaseIdentity, Repository: "origin/team/a", Path: "bot", Revoke: true},
			{Kind: stateport.GrantPVC, Repository: "origin/team/a", Path: "cache"},
		}, nil
	}
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal("revoked delegations prevented rollback", err)
	}
	if reads != 2 || f.charts.History.Latest.Version != "v0.30.26" || readUpgradeRecord(t, f).State != "done" {
		t.Fatal("rollback did not check grants and restore the earlier release", reads)
	}
}

func TestRollbackRefusesUnavailableGrantFacts(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(boolText(missing), func(t *testing.T) {
			f, m := grantRollbackFixture(t, "v0.30.28")
			m.AuthorityGrants = nil
			code := "wiring"
			if !missing {
				m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) { return nil, errors.New("offline") }
				code = "authority-read"
			}
			assertRollbackGrantRefusal(t, f, m, code)
		})
	}
}

func TestUpgradeAndRollbackBeforeDelegationsSkipGrantReads(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(boolText(rollback), func(t *testing.T) {
			var f fixture
			var m installer.Maintenance
			if rollback {
				f, m = grantRollbackFixture(t, "v0.30.27")
			} else {
				f, m = delegationDowngradeFixture(t, "v0.30.27")
			}
			reads := 0
			m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) {
				reads++
				return nil, errors.New("older server cannot report delegated grants")
			}
			if rollback {
				if err := m.Rollback(t.Context()); err != nil {
					t.Fatal("unreadable grants prevented an older rollback", err)
				}
			} else {
				target := loadFixture(t, releaseFor(t, "v0.30.26", 1))
				plan, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
				if plan != nil {
					defer plan.Plan.Close()
				}
				applyGrantCompatibleUpgrade(t, m, plan, err)
			}
			if reads != 0 || f.charts.History.Latest.Version != "v0.30.26" {
				t.Fatal("older downgrade read grants or did not restore the earlier release", reads)
			}
		})
	}
}
