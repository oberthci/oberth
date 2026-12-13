package installer_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func upgradedRollbackFixture(t *testing.T) (fixture, installer.Maintenance) {
	t.Helper()
	f, m := maintenanceFixture(t)
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plan.Plan.Close)
	if _, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	return f, m
}

func TestRollbackRefusesLiveHoldsWithoutWritesThenCanContinue(t *testing.T) {
	f, m := upgradedRollbackFixture(t)
	holds := 2
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) { return installer.HoldSummary{Count: holds}, nil }
	finalizers := 0
	f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error { finalizers++; return nil }
	before, history, applies := directoryBytes(t, f.dir), f.charts.History, len(f.charts.Applies)
	err := m.Rollback(t.Context())
	assertLiveHoldsRefusal(t, err)
	for _, text := range []string{"Step: check live holds", "Object: Workflow", "Changes: none"} {
		if !strings.Contains(err.Error(), text) {
			t.Fatal("rollback hold refusal lost context", err)
		}
	}
	if finalizers != 0 || len(f.charts.Applies) != applies || !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || !reflect.DeepEqual(history, f.charts.History) {
		t.Fatal("live-hold refusal changed installation")
	}
	holds = 0
	if err := m.Rollback(t.Context()); err != nil {
		t.Fatal("drained rollback cannot continue", err)
	}
	holds = 2
	finalizers = 0
	if err := m.Rollback(t.Context()); err != nil || finalizers != 0 {
		t.Fatal("completed rollback was replayed", err, finalizers)
	}
}

func TestRollbackHoldReadFailureStopsBeforeFinalizers(t *testing.T) {
	f, m := upgradedRollbackFixture(t)
	failure := errors.New("hold query unavailable")
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) { return installer.HoldSummary{}, failure }
	f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error {
		t.Fatal("unreadable holds changed finalizers")
		return nil
	}
	before := directoryBytes(t, f.dir)
	err := m.Rollback(t.Context())
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "Step: check live holds") || !reflect.DeepEqual(before, directoryBytes(t, f.dir)) {
		t.Fatal("unreadable holds lost refusal or changed state", err)
	}
}

func TestRollbackFinalizerStopNamesCauseAndCanBeRestarted(t *testing.T) {
	f, m := upgradedRollbackFixture(t)
	failure := errors.New("workflow mutation refused")
	calls := 0
	f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error { calls++; return failure }
	applies := len(f.charts.Applies)
	err := m.Rollback(t.Context())
	for _, text := range []string{"Step: release archive finalizers", "Object: Workflow oberth-runs/*", "Cause: workflow mutation refused", "Changes: rollback writes may"} {
		if err == nil || !strings.Contains(err.Error(), text) {
			t.Fatal("finalizer stop lost context", text, err)
		}
	}
	if !errors.Is(err, failure) || calls != 1 || len(f.charts.Applies) != applies {
		t.Fatal("failed rollback repeated writes", err, calls)
	}
	f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error { calls++; return nil }
	if err := m.Rollback(t.Context()); err != nil || len(f.charts.Applies) != applies+1 {
		t.Fatal("stopped rollback did not restart exactly once", err)
	}
}

func TestRollbackRechecksLiveHoldsBeforeWrites(t *testing.T) {
	f, m := upgradedRollbackFixture(t)
	checks := 0
	m.LiveHolds = func(context.Context) (installer.HoldSummary, error) {
		checks++
		return installer.HoldSummary{Count: 2 * (checks - 1)}, nil
	}
	f.engine.Finalizers = func(context.Context, installer.FinalizerScope) error {
		t.Fatal("new hold did not stop finalizers")
		return nil
	}
	before, applies := directoryBytes(t, f.dir), len(f.charts.Applies)
	err := m.Rollback(t.Context())
	assertLiveHoldsRefusal(t, err)
	if checks != 2 || len(f.charts.Applies) != applies || !reflect.DeepEqual(before, directoryBytes(t, f.dir)) {
		t.Fatal("hold that arrived during preflight changed installation", checks)
	}
}

func TestRollbackCompletionReadStopNamesCauseAndChanges(t *testing.T) {
	_, m := upgradedRollbackFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := m.RolledBack(ctx)
	for _, text := range []string{"Step: read completed release history", "Object: Helm release", "Cause: context canceled", "Changes: rollback writes may"} {
		if err == nil || !strings.Contains(err.Error(), text) {
			t.Fatal("completion read lost context", text, err)
		}
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("completion read lost cancellation", err)
	}
}
