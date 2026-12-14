package installer_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestSourceSizingChecksArchiveStorageBeforePreview(t *testing.T) {
	for _, tc := range []struct {
		runs int
		size string
		fits bool
	}{
		{4, "10Gi", true}, {30, "10Gi", true}, {32, "10Gi", true},
		{33, "10Gi", false}, {100, "10Gi", false}, {100, "24Gi", true},
		{30, "9408Mi", true}, {30, "9407Mi", false},
		{30, "9865003008", true}, {30, "9865003007", false},
		{4, "invalid", false}, {4, "-10Gi", false},
	} {
		f := setup(t)
		f.choices.SourceConcurrentRuns = new(tc.runs)
		f.choices.Values = map[string]any{"storage": map[string]any{"size": tc.size}}
		p, err := f.engine.Prepare(t.Context(), f.release, f.choices)
		if tc.fits {
			if err != nil {
				t.Fatal("sufficient storage refused", tc, err)
			}
			p.Close()
			continue
		}
		var problem *installer.Problem
		if !errors.As(err, &problem) || problem.Code != "source-delivery-storage" || len(problem.Reason) > 40 || len(problem.Remedy) > 120 || !strings.Contains(problem.Remedy, "expand an existing PVC first") || len(f.charts.Previews) != 0 {
			t.Fatal("archive storage reached Preview", tc, err)
		}
	}
}

func TestSourceSizingKeepsSelectionAcrossUpgradeAndRollback(t *testing.T) {
	t.Parallel()
	for _, runs := range []*int{nil, new(4), new(30)} {
		t.Run(jsonOf(t, runs), func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.choices.SourceConcurrentRuns = runs
			apply(t, f, prepare(t, f))
			assertSavedSourceChoice(t, f, runs)
			f.choices = installer.Choices{Context: "test"}
			apply(t, f, prepare(t, f))
			assertSavedSourceChoice(t, f, runs)
			m := upgradeFixtureAfter(t, &f)
			p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Plan.Close()
			if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err != nil {
				t.Fatal(err)
			}
			assertSavedSourceChoice(t, f, runs)
			if err = m.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			assertSavedSourceChoice(t, f, runs)
		})
	}
}

func assertSavedSourceChoice(t *testing.T, f fixture, runs *int) {
	t.Helper()
	value, selected := f.charts.History.Latest.Values["sourceDelivery"]
	if runs == nil {
		if selected {
			t.Fatal("chart default became a saved sizing choice", value)
		}
	} else if !selected || jsonOf(t, value) != jsonOf(t, map[string]any{"concurrentRuns": *runs}) {
		t.Fatal("explicit sizing choice lost", value, *runs)
	}
}
