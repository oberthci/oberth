package installer_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestLegacySizingUpgradeReviewsHistoricalCeiling(t *testing.T) {
	for _, tc := range []struct {
		saved                    int
		parallel                 any
		review, retained, native string
	}{
		{0, nil, "Parallel runs: 3 (CPU sized)", "Parallel runs: 3 (CPU sized)", "3"},
		{8, float64(8), "Parallel runs: 3 -> 8 (--parallel overrides CPU sizing)", "Parallel runs: 8 (--parallel overrides CPU sizing)", "8"},
		{4, float64(4), "Parallel runs: 3 -> 4 (--parallel overrides CPU sizing)", "Parallel runs: 4 (--parallel overrides CPU sizing)", "4"},
	} {
		t.Run(fmt.Sprint(tc.saved), func(t *testing.T) {
			f := legacySizingFixture(t, tc.saved)
			m := upgradeFixtureAfter(t, &f)
			p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Plan.Close()
			assertSizingReview(t, p.Plan, tc.review)
			if len(f.charts.Applies) != 1 {
				t.Fatal("review applied an upgrade")
			}
			if f.charts.History.Deployed.Values["runs"].(map[string]any)["parallel"] != float64(tc.saved) {
				t.Fatal("review mutated stored history")
			}
			apply(t, f, p.Plan)
			deployed := f.charts.History.Deployed.Values["runs"].(map[string]any)
			if deployed["parallel"] != tc.parallel {
				t.Fatal("saved choice migrated incorrectly", deployed)
			}
			last := f.charts.Applies[len(f.charts.Applies)-1]
			files, err := installer.Render(last.Chart, last.Values, last.Namespace)
			if err != nil {
				t.Fatal(err)
			}
			data := object(t, chartObjects(t, files), "ConfigMap", "oberth-controller-config")["data"].(map[string]any)
			if data["parallelism"] != tc.native {
				t.Fatal("upgrade deployed wrong native parallelism", data)
			}
			f.choices = installer.Choices{Context: "test"}
			assertSizingReview(t, prepare(t, f), tc.retained)
		})
	}
}

func legacySizingFixture(t *testing.T, saved int) fixture {
	t.Helper()
	f := setup(t)
	var err error
	f.choices.Values, err = installer.RunSizingChoices(sizingFixture)
	if err != nil {
		t.Fatal(err)
	}
	apply(t, f, prepare(t, f))
	// Reproduce values persisted by the prior chart, then decode a fresh record.
	runs := f.charts.History.Deployed.Values["runs"].(map[string]any)
	runs["parallel"] = saved
	delete(runs, "effectiveParallel")
	raw, err := json.Marshal(f.charts.History.Deployed.Values)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	f.charts.History.Deployed.Values = stored
	f.choices = installer.Choices{Context: "test"}
	return f
}

func TestLegacySizingUpgradeHonorsExplicitUnlimited(t *testing.T) {
	f := legacySizingFixture(t, 0)
	zero := 0
	f.choices.Parallel = &zero
	m := upgradeFixtureAfter(t, &f)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	assertSizingReview(t, p.Plan, "Parallel runs: 3 -> 0 (--parallel overrides CPU sizing)")
	apply(t, f, p.Plan)
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 0 (--parallel overrides CPU sizing)")
}

func TestRunSizingReviewDistinguishesFallbackFromExplicitFour(t *testing.T) {
	f := setup(t)
	assertSizingReview(t, prepare(t, f), "Parallel runs: 4 (fallback; --parallel auto)")
	four := 4
	f.choices.Parallel = &four
	if line := prepare(t, f).Review(); !strings.Contains(strings.Join(line, "\n"), "Parallel runs: 4 (--parallel N)") {
		t.Fatal("explicit four mislabeled", line)
	}
}
