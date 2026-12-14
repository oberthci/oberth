package installer_test

import (
	"encoding/json"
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
		"TTL secondsAfterSuccess: 60 -> 300",
		"Workflow: TTL secondsAfterCompletion: 3600 -> 86400",
		`podGC: {"strategy":"OnWorkflowCompletion"} -> off; archive handoff`,
		"Scratch: limit/container: none -> 8Gi",
		"release: 30000 -> 40000",
		"qualification: 10000 -> removed (class retained)",
		"promotion: 20000 -> removed (class retained)",
		"PriorityClass: lint: 0 -> removed (class retained)",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("review omits %q\n%s", want, review)
		}
	}
	if strings.Contains(review, "request/container") {
		t.Fatal("compact review includes unchanged scratch request", review)
	}
	for _, group := range []string{"PriorityClass:", "Scratch:", "Workflow:"} {
		if strings.Count(review, group) != 1 {
			t.Fatal("compact review did not group native changes", group, review)
		}
	}
	detail := nativeTuningDetail(t, p.Plan)
	if !strings.Contains(detail, "Scratch request/container: 1Gi -> 1Gi") ||
		!strings.Contains(detail, "PriorityClass release: 30000 -> 40000") {
		t.Fatal("detail omits current and target tuning", detail)
	}
	if len(f.charts.Applies) != 1 {
		t.Fatal("upgrade review applied configuration")
	}
}

func TestRunSizingExplicitOverridePersistsAndNullRestoresAutomatic(t *testing.T) {
	t.Parallel()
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
	assertSizingReview(t, p, "Parallel runs: 2 -> 8 (--parallel)")
	apply(t, f, p)
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 8 (saved choice)")
	f.choices.Values = map[string]any{"runs": map[string]any{"parallel": nil}}
	p = prepare(t, f)
	assertSizingReview(t, p, "Parallel runs: 8 -> 2 (--parallel)")
	apply(t, f, p)
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 2; the limit is calculated from available CPU.")
}

func TestNativeTuningUnchangedValuesStayInDetail(t *testing.T) {
	f := setup(t)
	p := prepare(t, f)
	for _, want := range []string{
		"PriorityClass release: 30000", "PriorityClass promotion: 20000",
		"PriorityClass qualification: 10000", "PriorityClass lint: 0",
		"Scratch request/container: 1Gi", "Scratch limit/container: none",
		"Workflow TTL secondsAfterSuccess: 300", "Workflow TTL secondsAfterCompletion: 86400",
		"Workflow podGC: off; archive handoff",
	} {
		if !strings.Contains(nativeTuningDetail(t, p), want) {
			t.Fatalf("detail omits %q", want)
		}
	}
	assertCompactNativeTuning(t, p, "Native tuning: use target release defaults; see --detail.")
	apply(t, f, p)
	p = prepare(t, f)
	assertCompactNativeTuning(t, p, "Native tuning: keep current choices; see --detail for target defaults.")
	for _, want := range []string{
		"PriorityClass release: 30000 -> 30000", "PriorityClass promotion: 20000 -> 20000",
		"PriorityClass qualification: 10000 -> 10000", "PriorityClass lint: 0 -> 0",
		"Scratch request/container: 1Gi -> 1Gi", "Scratch limit/container: none -> none",
		"Workflow TTL secondsAfterSuccess: 300 -> 300", "Workflow TTL secondsAfterCompletion: 86400 -> 86400",
		"Workflow podGC: off; archive handoff -> off; archive handoff",
	} {
		if !strings.Contains(nativeTuningDetail(t, p), want) {
			t.Fatalf("detail omits %q", want)
		}
	}
}

func nativeTuningDetail(t *testing.T, p *installer.Plan) string {
	t.Helper()
	var detail struct {
		Tuning []string `json:"native_tuning"`
	}
	if err := json.Unmarshal([]byte(strings.Join(p.Detail(), "\n")), &detail); err != nil {
		t.Fatal(err)
	}
	return strings.Join(detail.Tuning, "\n")
}

func assertCompactNativeTuning(t *testing.T, p *installer.Plan, summary string) {
	t.Helper()
	var tuning []string
	for _, line := range p.Review() {
		for _, prefix := range []string{"Native tuning", "PriorityClass", "Scratch", "Workflow TTL", "Workflow podGC", "Workflow:"} {
			if strings.HasPrefix(line, prefix) {
				tuning = append(tuning, line)
			}
		}
	}
	if len(tuning) != 1 || tuning[0] != summary {
		t.Fatal("unchanged native tuning must occupy one summary line", tuning)
	}
}
