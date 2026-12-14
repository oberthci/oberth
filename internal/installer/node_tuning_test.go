package installer_test

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/installer"
	"helm.sh/helm/v3/pkg/chart/loader"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"
)

const sizingFixture = `{"allocatableMilliCPU":10500,"nonRunMilliCPU":1100,"typicalPodMilliCPU":[2000,500,500]}`

func TestNodeTuningCapUsesWholeRunRequestsAndExplicitOverride(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		chosen any
		cpu    int
		want   string
	}{{nil, 10500, "2"}, {nil, 16500, "4"}, {0, 10500, "0"}, {2, 10500, "2"}, {8, 10500, "8"}} {
		t.Run(jsonOf(t, []any{tc.chosen, tc.cpu}), func(t *testing.T) {
			t.Parallel()
			values, err := installer.RunSizingChoices(sizingFixture)
			if err != nil {
				t.Fatal(err)
			}
			runs := values["runs"].(map[string]any)
			runs["parallel"] = tc.chosen
			runs["sizing"].(map[string]any)["allocatableMilliCPU"] = tc.cpu
			data := object(t, rendered(t, values), "ConfigMap", "oberth-controller-config")["data"].(map[string]any)
			if data["parallelism"] != tc.want {
				t.Fatal(tc, data["parallelism"])
			}
			if runs["parallel"] != tc.chosen {
				t.Fatal("render mutated explicit override")
			}
		})
	}
}

func TestNodeTuningSizingSurvivesUpgradeAndReviewIsOneBoundedLine(t *testing.T) {
	f := setup(t)
	var err error
	f.choices.Values, err = installer.RunSizingChoices(sizingFixture)
	if err != nil {
		t.Fatal(err)
	}
	p := prepare(t, f)
	assertSizingReview(t, p, "Parallel runs: 2; the limit is calculated from available CPU.")
	apply(t, f, p)
	last := f.charts.Applies[len(f.charts.Applies)-1]
	if last.Values["runs"].(map[string]any)["parallel"] != nil {
		t.Fatal("derived cap became a saved override")
	}
	f.choices = installer.Choices{Context: "test"}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 2; the limit is calculated from available CPU.")
	f.choices.Values, err = installer.RunSizingChoices(strings.Replace(sizingFixture, "10500", "16500", 1))
	if err != nil {
		t.Fatal(err)
	}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 2 -> 4; the limit is calculated from available CPU.")
}

func TestNodeTuningReviewShowsExistingCapWhenSizingIsAdded(t *testing.T) {
	f := setup(t)
	apply(t, f, prepare(t, f))
	var err error
	f.choices.Values, err = installer.RunSizingChoices(sizingFixture)
	if err != nil {
		t.Fatal(err)
	}
	assertSizingReview(t, prepare(t, f), "Parallel runs: 4 -> 2; the limit is calculated from available CPU.")
}

func TestNodeTuningReviewShowsSourceDeliveryBelowEffectiveRunCap(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		chosen int
		source *int
		sized  bool
		want   string
	}{
		{"default source below cap", 8, nil, true, "Source delivery sized for 4 runs, below the run cap of 8."},
		{"explicit source below cap", 8, new(3), true, "Source delivery sized for 3 runs, below the run cap of 8."},
		{"source equals effective cap", 8, new(8), true, ""},
		{"source exceeds effective cap", 8, new(9), true, ""},
		{"explicit override limits cap", 3, nil, true, ""},
		{"unsized cap", 8, nil, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			f.choices.Parallel, f.choices.SourceConcurrentRuns = &tc.chosen, tc.source
			if tc.sized {
				var err error
				f.choices.Values, err = installer.RunSizingChoices(strings.Replace(sizingFixture, "10500", "16500", 1))
				if err != nil {
					t.Fatal(err)
				}
			}
			p := prepare(t, f)
			assertSourceRunCapReview(t, p, tc.want)
			apply(t, f, p)
			f.choices = installer.Choices{Context: "test"}
			assertSourceRunCapReview(t, prepare(t, f), tc.want)
		})
	}
}

func assertSourceRunCapReview(t *testing.T, p *installer.Plan, want string) {
	t.Helper()
	var found []string
	for _, line := range p.Review() {
		if strings.HasPrefix(line, "Source delivery sized for") {
			found = append(found, line)
		}
	}
	if want == "" {
		if len(found) != 0 {
			t.Fatal("unexpected source/run cap Review", found)
		}
		return
	}
	if len(found) != 1 {
		t.Fatal("source/run cap Review row count", found, p.Review())
	}
	if found[0] != want || len(found[0]) > 80 {
		t.Fatal("source/run cap Review differs or wraps", found[0])
	}
}

func assertSizingReview(t *testing.T, p *installer.Plan, want string) {
	t.Helper()
	count := 0
	for _, line := range p.Review() {
		if strings.HasPrefix(line, "Parallel runs:") {
			count++
			if line != want || len(line) > 80 {
				t.Fatal(line)
			}
		}
	}
	if count != 1 {
		t.Fatal("sizing has more than one Review line", p.Review())
	}
}

func TestNodeTuningRefusesMalformedSizing(t *testing.T) {
	for _, raw := range []string{`{}`, `{"allocatableMilliCPU":10500,"typicalPodMilliCPU":[1]}`, `{"allocatableMilliCPU":10500,"nonRunMilliCPU":0,"typicalPodMilliCPU":[0]}`, strings.Replace(sizingFixture, "10500", "1.5", 1), strings.Replace(sizingFixture, "1100", "-1", 1), strings.Replace(sizingFixture, "1100", "null", 1), sizingFixture + ` {}`, strings.Replace(sizingFixture, "nonRunMilliCPU", "unknown", 1)} {
		if _, err := installer.RunSizingChoices(raw); err == nil {
			t.Fatal("invalid sizing accepted", raw)
		}
	}
}

func TestNodeTuningRefusesStarvedControls(t *testing.T) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, component := range []string{"server", "controller", "store"} {
		values, err := installer.ResourceChoices(`{"` + component + `":{"requests":{"cpu":"1m","memory":"1Mi"}}}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = installer.Render(ch, values, "oberth"); err != nil {
			t.Fatal(component, err)
		}
		f := setup(t)
		f.choices.Values = values
		if p, err := f.engine.Prepare(t.Context(), f.release, f.choices); err == nil {
			p.Close()
			t.Fatal("installer accepted starved control", component)
		} else if !strings.Contains(err.Error(), "Control requests") || len(f.charts.Previews) != 0 {
			t.Fatal("floor refusal missed review boundary", err)
		}
	}
	values, err := installer.RunSizingChoices(strings.Replace(sizingFixture, "10500", "1500", 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = installer.Render(ch, values, "oberth"); err == nil || !strings.Contains(err.Error(), "No CPU remains") {
		t.Fatal(err)
	}
}

func TestNodeTuningDefaultsBoundScratchRetentionAndNativeOrder(t *testing.T) {
	for _, namespace := range []string{"oberth", "second"} {
		objects := renderedIn(t, nil, namespace)
		var limit corev1.LimitRange
		decodeObject(t, object(t, objects, "LimitRange", "oberth-run-defaults"), &limit)
		item := limit.Spec.Limits[0]
		request := item.DefaultRequest[corev1.ResourceEphemeralStorage]
		if len(item.DefaultRequest) != 1 || request.Cmp(resource.MustParse("1Gi")) != 0 || len(item.Default) != 0 {
			t.Fatal(limit)
		}
		data := object(t, objects, "ConfigMap", "oberth-controller-config")["data"].(map[string]any)
		var defaults wf.Workflow
		if err := yaml.Unmarshal([]byte(data["workflowDefaults"].(string)), &defaults); err != nil {
			t.Fatal(err)
		}
		if defaults.Spec.TTLStrategy == nil || *defaults.Spec.TTLStrategy.SecondsAfterCompletion != 86400 || *defaults.Spec.TTLStrategy.SecondsAfterSuccess != 300 || defaults.Spec.PodGC != nil {
			t.Fatal(defaults.Spec)
		}
		if defaults.Spec.PodPriorityClassName != "oberth-run-"+namespace+"-lint" {
			t.Fatal(defaults.Spec.PodPriorityClassName)
		}
		assertNativeTiers(t, objects, namespace)
	}
}

func assertNativeTiers(t *testing.T, objects []map[string]any, namespace string) {
	t.Helper()
	previous := float64(1000000)
	for _, tier := range []string{"release", "promotion", "qualification", "lint"} {
		class := object(t, objects, "PriorityClass", "oberth-run-"+namespace+"-"+tier)
		if class["value"].(float64) >= previous || class["preemptionPolicy"] != "Never" {
			t.Fatal(class)
		}
		previous = class["value"].(float64)
	}
}

func TestNodeTuningReservesRenderedControls(t *testing.T) {
	values, err := installer.RunSizingChoices(sizingFixture)
	if err != nil {
		t.Fatal(err)
	}
	values["resources"] = map[string]any{"requests": map[string]any{"cpu": "3500m"}}
	data := object(t, rendered(t, values), "ConfigMap", "oberth-controller-config")["data"].(map[string]any)
	if data["parallelism"] != "1" {
		t.Fatal("rendered controls were not reserved", data["parallelism"])
	}
}

func TestNodeTuningRejectsInvertedNativeTiers(t *testing.T) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		t.Fatal(err)
	}
	values, err := installer.RunPriorityChoices(`{"release":0,"lint":10000}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = installer.Render(ch, values, "oberth"); err == nil || !strings.Contains(err.Error(), "release above CI") {
		t.Fatal("inverted classes passed", err)
	}
}

func TestNodeTuningReviewLargestChoiceFits80Columns(t *testing.T) {
	f := setup(t)
	var err error
	f.choices.Values, err = installer.RunSizingChoices(`{"allocatableMilliCPU":1000000,"nonRunMilliCPU":0,"typicalPodMilliCPU":[1]}`)
	if err != nil {
		t.Fatal(err)
	}
	cap := int(^uint(0) >> 1)
	f.choices.Parallel = &cap
	apply(t, f, prepare(t, f))
	f.choices.Values, err = installer.RunSizingChoices(`{"allocatableMilliCPU":10500,"nonRunMilliCPU":1100,"typicalPodMilliCPU":[2000,500,500]}`)
	if err != nil {
		t.Fatal(err)
	}
	p := prepare(t, f)
	lines := 0
	for _, line := range p.Review() {
		if strings.HasPrefix(line, "Parallel runs:") {
			lines++
			if len(line) > 80 {
				t.Fatal("Review line exceeds 80 columns", len(line), line)
			}
		}
	}
	if lines != 1 {
		t.Fatal("Review repeated run sizing", p.Review())
	}
}

func TestNodeTuningDoesNotHideInvalidExplicitOverride(t *testing.T) {
	ch, err := loader.Load(chartPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []any{"many", 1.5, -1} {
		values, err := installer.RunSizingChoices(sizingFixture)
		if err != nil {
			t.Fatal(err)
		}
		values["runs"].(map[string]any)["parallel"] = invalid
		if _, err = installer.Render(ch, values, "oberth"); err == nil {
			t.Fatal("sizing hid invalid parallel input", invalid)
		}
	}
}
