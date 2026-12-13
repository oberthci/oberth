package installer_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestStoppedRollbackKeepsTargetAfterUpgrade(t *testing.T) {
	for _, stage := range []string{"not started", "before chart", "after chart", "readiness", "after readiness"} {
		for _, forward := range []bool{false, true} {
			direction := "rollback"
			if forward {
				direction = "upgrade then rollback"
			}
			t.Run(stage+"/"+direction, func(t *testing.T) {
				t.Parallel()
				stoppedRollbackTarget(t, stage, forward)
			})
		}
	}
}

func stoppedRollbackTarget(t *testing.T, stage string, forward bool) {
	t.Helper()
	f, m := rollbackTargetFixture(t)
	original := readUpgradeRecord(t, f)
	if stage != "not started" {
		interruptTargetRollback(t, f, m, stage)
	}
	if forward {
		repeatRollbackTarget(t, f, m, stage)
	}
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal("original rollback cannot continue", err)
	}
	if f.charts.History.Latest.Version != original.Source.Version || !m.RollbackFinished() {
		t.Fatal("original rollback target was lost", f.charts.History.Latest.Version, original.Source.Version)
	}
	if profile := savedRotationProfile(t, f); profile.ServerVersion != original.Source.Version {
		t.Fatal("restored server and profile disagree", profile.ServerVersion)
	}
}

func repeatRollbackTarget(t *testing.T, f fixture, m installer.Maintenance, stage string) {
	t.Helper()
	original := readUpgradeRecord(t, f)
	applies := len(f.charts.Applies)
	upgradeTarget(t, f, m, f.release)
	record := readUpgradeRecord(t, f)
	if record.Source.Version != original.Source.Version {
		t.Error("same-target upgrade replaced the original rollback source", original.Source.Version, record.Source.Version)
	}
	if stage == "not started" || stage == "before chart" {
		if len(f.charts.Applies) != applies || !reflect.DeepEqual(record, original) {
			t.Error("ready target completion replaced its recovery evidence or reapplied the chart")
		}
	}
}

func rollbackTargetFixture(t *testing.T) (fixture, installer.Maintenance) {
	t.Helper()
	f, m := maintenanceFixture(t)
	f.release = loadFixture(t, releaseFor(t, "v0.30.25", 1))
	f.engine.CheckEndpoint = func(_ context.Context, p installer.Profile) error {
		if p.ServerVersion != f.charts.History.Latest.Version {
			return errors.New("server is running another release")
		}
		return nil
	}
	m.LiveState = func(context.Context) (stateport.Options, error) { return m.Options, nil }
	upgradeTarget(t, f, m, f.release)
	return f, m
}

func upgradeTarget(t *testing.T, f fixture, m installer.Maintenance, target installer.Release) []string {
	t.Helper()
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal("upgrade review has no way forward", err)
	}
	defer p.Plan.Close()
	result, err := m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	if err != nil || result.Profile.ServerVersion != target.Version() || f.charts.History.Latest.Version != target.Version() {
		t.Fatal("upgrade did not leave its target working", err)
	}
	return p.Plan.Review()
}

func interruptTargetRollback(t *testing.T, f fixture, m installer.Maintenance, stage string) {
	t.Helper()
	endpoint, finalizers := f.engine.CheckEndpoint, f.engine.Finalizers
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	switch stage {
	case "before chart":
		f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error { return context.Canceled }
	case "after chart":
		f.charts.Fail = context.Canceled
	case "readiness":
		f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { cancel(); return context.Canceled }
	case "after readiness":
		calls := 0
		f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error {
			calls++
			if calls == 2 {
				return context.Canceled
			}
			return nil
		}
	}
	err := m.Rollback(ctx)
	f.engine.CheckEndpoint, f.engine.Finalizers, f.charts.Fail = endpoint, finalizers, nil
	if !errors.Is(err, context.Canceled) || m.RollbackFinished() {
		t.Fatal("rollback did not stop at the requested boundary", stage, err)
	}
}

func TestNextUpgradeMovesRollbackSourceForward(t *testing.T) {
	t.Parallel()
	f, m := rollbackTargetFixture(t)
	next := loadFixture(t, releaseFor(t, "v0.30.26", 1))
	upgradeTarget(t, f, m, next)
	if record := readUpgradeRecord(t, f); record.Source.Version != f.release.Version() || record.TargetVersion != next.Version() {
		t.Fatal("new release retained an obsolete rollback source", record.Source.Version, record.TargetVersion)
	}
	if err := m.Rollback(t.Context()); err != nil || f.charts.History.Latest.Version != f.release.Version() {
		t.Fatal("new release cannot roll back to its predecessor", err)
	}
}

func TestFinishedRollbackCanUpgradeAgain(t *testing.T) {
	t.Parallel()
	f, m := rollbackTargetFixture(t)
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	upgradeTarget(t, f, m, f.release)
	if err := m.Rollback(t.Context()); err != nil || f.charts.History.Latest.Version != "v0.30.24" {
		t.Fatal("finished rollback prevented a new transition", err)
	}
}

func TestSameTargetUpgradeAppliesSettingsWithoutMovingRollback(t *testing.T) {
	t.Parallel()
	f, m := rollbackTargetFixture(t)
	original := readUpgradeRecord(t, f).Source
	f.choices.Values = map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "4"}}}
	f.choices.SourceConcurrentRuns, f.choices.Parallel = new(30), new(6)
	f.choices.WebURLs = []string{"https://browser.example"}
	f.choices.SourcePins = workflowpolicy.SourcePolicy{"origin/team/widget": {"origin/team/source"}}
	review := upgradeTarget(t, f, m, f.release)
	if !strings.Contains(strings.Join(review, "\n"), "Repair: roll back the interrupted change, then apply this release.") {
		t.Fatal("settings repair was not reviewed before approval")
	}
	if got := f.charts.History.Latest.Values["resources"].(map[string]any)["requests"].(map[string]any)["cpu"]; got != "4" {
		t.Fatal("same-target upgrade dropped the requested settings", got)
	}
	if readUpgradeRecord(t, f).Source.Version != original.Version {
		t.Fatal("settings update replaced the original rollback source")
	}
	assertSavedSourceChoice(t, f, new(30))
	public := f.charts.History.Latest.Values["server"].(map[string]any)["public"].(map[string]any)
	parallel := f.charts.History.Latest.Values["runs"].(map[string]any)["parallel"]
	if jsonOf(t, public["web_urls"]) != `["https://browser.example"]` || jsonOf(t, parallel) != "6" {
		t.Fatal("settings repair dropped public origins or parallelism")
	}
	if jsonOf(t, appliedSourcePins(t, f)) != `{"origin/team/widget":["origin/team/source"]}` {
		t.Fatal("settings repair dropped the source pin")
	}
	if err := m.Rollback(t.Context()); err != nil || f.charts.History.Latest.Version != original.Version {
		t.Fatal("settings update lost its way back", err)
	}
}

func TestRepeatedCrossSchemaTargetKeepsRecoveryEvidence(t *testing.T) {
	t.Parallel()
	f, m, target := interruptedCrossSchemaFixture(t)
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	upgradeTarget(t, f, m, target)
	original, applies := readUpgradeRecord(t, f), len(f.charts.Applies)
	upgradeTarget(t, f, m, target)
	if !reflect.DeepEqual(original, readUpgradeRecord(t, f)) || len(f.charts.Applies) != applies {
		t.Fatal("repeated target replaced the pre-migration recovery evidence")
	}
	if err := m.Rollback(t.Context()); err == nil {
		t.Fatal("repeated target erased the schema rollback boundary")
	}
	f.choices.Values = map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "4"}}}
	p, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
	if p != nil {
		p.Plan.Close()
	}
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || refusal.Code != "repair-schema" || !reflect.DeepEqual(original, readUpgradeRecord(t, f)) {
		t.Fatal("changed settings erased the migration recovery boundary", err)
	}
}

func TestRepeatedTargetRepairCanStopBeforeApplyAndContinue(t *testing.T) {
	t.Parallel()
	f, m := rollbackTargetFixture(t)
	f.choices.Values = map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "4"}}}
	source := m.Source
	m.Source = snapshotFunc(func(context.Context, stateport.Options, io.Writer) (stateport.BackupReport, error) {
		return stateport.BackupReport{}, context.Canceled
	})
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	p.Plan.Close()
	if !errors.Is(err, context.Canceled) || f.charts.History.Latest.Version != "v0.30.24" {
		t.Fatal("repair did not stop after restoring the predecessor", err)
	}
	m.Source = source
	upgradeTarget(t, f, m, f.release)
	if err := m.Rollback(t.Context()); err != nil || f.charts.History.Latest.Version != "v0.30.24" {
		t.Fatal("stopped settings repair lost both directions", err)
	}
}
