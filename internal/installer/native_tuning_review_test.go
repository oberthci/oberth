package installer_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestNativeTuningUpgradeReviewShowsValuesAndRemovals(t *testing.T) {
	f := setup(t)
	apply(t, f, prepare(t, f))
	// A previous release's frozen defaults differ from the target chart's defaults.
	old := f.charts.History.Deployed.Values
	controller := old["argoNative"].(map[string]any)["controller"].(map[string]any)
	spec := controller["workflowDefaults"].(map[string]any)["spec"].(map[string]any)
	spec["ttlStrategy"] = map[string]any{"secondsAfterSuccess": 60, "secondsAfterCompletion": 3600}
	spec["podGC"] = map[string]any{"strategy": "OnWorkflowCompletion"}
	f.choices.Values = map[string]any{
		"runs":      map[string]any{"priorityClasses": map[string]any{"release": 40000}},
		"runPolicy": runPolicyFixture()["runPolicy"],
	}
	m := upgradeFixtureAfter(t, &f)
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	review := strings.Join(p.Plan.Review(), "\n")
	for _, want := range []string{
		"Workflow TTL secondsAfterSuccess: 60 -> 300",
		"Workflow TTL secondsAfterCompletion: 3600 -> 86400",
		`Workflow podGC: {"strategy":"OnWorkflowCompletion"} -> off; archive handoff`,
		"Run scratch limit/container: none -> 8Gi",
		"Run scratch request/container: 1Gi",
		"PriorityClass release: 30000 -> 40000",
		"PriorityClass qualification: 10000 -> removed (class retained)",
		"PriorityClass promotion: 20000 -> removed (class retained)",
		"PriorityClass lint: 0 -> removed (class retained)",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("review omits %q\n%s", want, review)
		}
	}
	if len(f.charts.Applies) != 1 {
		t.Fatal("upgrade review applied configuration")
	}
}

func TestRunSizingExplicitOverridePersistsAndNullRestoresAutomatic(t *testing.T) {
	f := setup(t)
	var err error
	f.choices.Values, err = installer.RunSizingChoices(sizingFixture)
	if err != nil {
		t.Fatal(err)
	}
	apply(t, f, prepare(t, f))
	parallel := 8
	f.choices = installer.Choices{Context: "test", Parallel: &parallel}
	p := prepare(t, f)
	assertSizingReview(t, p, "Parallel runs: 3 -> 8 (--parallel overrides CPU sizing)")
	apply(t, f, p)
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 8 (--parallel overrides CPU sizing)")
	f.choices.Values = map[string]any{"runs": map[string]any{"parallel": nil}}
	p = prepare(t, f)
	assertSizingReview(t, p, "Parallel runs: 8 -> 3 (CPU sized)")
	apply(t, f, p)
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 3 (CPU sized)")
}
