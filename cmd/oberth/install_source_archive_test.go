package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestArchivedUpgradeAcceptsDefaultSourceSizing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, archivedUpgradeDefaultSourceSizing)
}

func archivedUpgradeDefaultSourceSizing(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		runs    *int
		refuses bool
	}{{nil, false}, {new(4), false}, {new(30), true}} {
		f, previous := archivedServicePortMaintenance(t)
		m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options, AuthorityGrants: func(ctx context.Context) ([]stateport.GrantChange, error) { return nil, ctx.Err() }}
		m.ReleaseFiles = func(context.Context, string) (fs.FS, error) { return os.DirFS(f.previous), nil }
		upgradeServicePortFixture(t, m, servicePortUpgrade{f.target, "v0.30.18", 8443})
		c := installer.Choices{Context: f.session.engine.Cluster.Context, SourceConcurrentRuns: tc.runs}
		// Persist the choice on the current chart, then select the archived chart
		// without another sizing flag. A saved non-default must still refuse.
		target, err := installer.LoadRelease(t.Context(), os.DirFS(f.target), "v0.30.18")
		if err != nil {
			t.Fatal(err)
		}
		p, err := m.PlanUpgrade(t.Context(), target, c, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
			t.Fatal(err)
		}
		p.Plan.Close()
		c.SourceConcurrentRuns = nil
		previews := len(f.charts.Previews)
		p, err = m.PlanUpgrade(t.Context(), previous, c, installer.UpgradeOptions{NoBackup: true})
		if tc.refuses {
			var problem *installer.Problem
			if !errors.As(err, &problem) || problem.Code != "source-delivery-chart" || len(f.charts.Previews) != previews {
				t.Fatal("archived chart dropped a saved explicit size", err)
			}
			continue
		}
		if err != nil {
			t.Fatal("archived chart refused default sizing", err)
		}
		if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
			t.Fatal(err)
		}
		p.Plan.Close()
		if _, present := f.charts.History.Latest.Values["sourceDelivery"]; present {
			t.Fatal("sizing value reached archived chart")
		}
	}
}
