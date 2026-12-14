package installer_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestLegacySizingUpgradeReviewsHistoricalCeiling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		saved                    int
		parallel                 any
		review, retained, native string
	}{
		{0, nil, "Parallel runs: 3 (saved default, now auto)", "Parallel runs: 3; the limit is calculated from available CPU.", "3"},
		{8, nil, "Parallel runs: 3 (saved default, now auto)", "Parallel runs: 3; the limit is calculated from available CPU.", "3"},
		{4, nil, "Parallel runs: 3 (saved default, now auto)", "Parallel runs: 3; the limit is calculated from available CPU.", "3"},
		{3, nil, "Parallel runs: 3 (saved default, now auto)", "Parallel runs: 3; the limit is calculated from available CPU.", "3"},
		{2, float64(2), "Parallel runs: 2 (saved choice)", "Parallel runs: 2 (saved choice)", "2"},
	} {
		t.Run(fmt.Sprint(tc.saved), func(t *testing.T) {
			t.Parallel()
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
	// Freeze the prior chart's server request in its historical values.
	f.choices.Values["resources"] = map[string]any{"requests": map[string]any{"cpu": "250m"}}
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
	assertSizingReview(t, p.Plan, "Parallel runs: 3 -> 0 (--parallel)")
	apply(t, f, p.Plan)
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 0 (saved choice)")
}

func TestRunSizingReviewDistinguishesFallbackFromExplicitFour(t *testing.T) {
	f := setup(t)
	assertSizingReview(t, prepare(t, f), "Parallel runs: 4 (fallback; --parallel auto)")
	four := 4
	f.choices.Parallel = &four
	if line := prepare(t, f).Review(); !strings.Contains(strings.Join(line, "\n"), "Parallel runs: 4 (--parallel)") {
		t.Fatal("explicit four mislabeled", line)
	}
}

func TestLegacyUnsizedParallelUpgradeKeepsSavedValue(t *testing.T) {
	t.Parallel()
	for _, saved := range []int{0, 8} {
		t.Run(fmt.Sprint(saved), func(t *testing.T) {
			t.Parallel()
			f := legacySizingFixture(t, saved)
			runs := f.charts.History.Deployed.Values["runs"].(map[string]any)
			runs["sizing"] = nil
			m := upgradeFixtureAfter(t, &f)
			p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Plan.Close()
			assertSizingReview(t, p.Plan, fmt.Sprintf("Parallel runs: %d (saved choice); Baseline Pod defaults: on (--no-pod-defaults)", saved))
			apply(t, f, p.Plan)
			deployed := f.charts.History.Deployed.Values["runs"].(map[string]any)
			if deployed["parallel"] != float64(saved) || deployed["effectiveParallel"] != saved {
				t.Fatal("unsized saved parallel changed", deployed)
			}
		})
	}
}

func TestLegacySizingUpgradeExplicitParallelWins(t *testing.T) {
	t.Parallel()
	for _, saved := range []int{0, 4, 8} {
		for _, selected := range []int{0, 2, 8, -1} {
			t.Run(fmt.Sprintf("saved%d/selected%d", saved, selected), func(t *testing.T) {
				t.Parallel()
				checkLegacyParallelUpgrade(t, saved, selected)
			})
		}
	}
}

func checkLegacyParallelUpgrade(t *testing.T, saved, selected int) {
	t.Helper()
	f := legacySizingFixture(t, saved)
	want := selected
	if selected < 0 {
		f.choices.Values = map[string]any{"runs": map[string]any{"parallel": nil}}
		want = 3
	} else {
		f.choices.Parallel = &selected
	}
	m := upgradeFixtureAfter(t, &f)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	value := fmt.Sprint(want)
	if want != 3 {
		value = "3 -> " + value
	}
	assertSizingReview(t, p.Plan, "Parallel runs: "+value+" (--parallel)")
	apply(t, f, p.Plan)
	deployed := f.charts.History.Deployed.Values["runs"].(map[string]any)
	if deployed["effectiveParallel"] != want || selected < 0 && deployed["parallel"] != nil || selected >= 0 && deployed["parallel"] != selected {
		t.Fatal("explicit parallel did not win", deployed)
	}
}
