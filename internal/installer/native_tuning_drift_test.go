package installer

import (
	"encoding/json"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestNativeTuningReviewReadsReleaseChartDefaults(t *testing.T) {
	t.Parallel()
	// Cases stay serial: both policies replace the same Plan request and review fields.
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	// Modify release bytes, rather than installer constants or operator choices.
	for _, file := range ch.Raw {
		switch file.Name {
		case "templates/run-scratch.yaml":
			file.Data = []byte(strings.Replace(string(file.Data), "defaultRequest: {ephemeral-storage: 1Gi}", "defaultRequest: {ephemeral-storage: 2Gi}\n      default: {ephemeral-storage: 16Gi}", 1))
		case "templates/run-priority.yaml":
			file.Data = []byte(strings.Replace(string(file.Data), `"release" 30000 "promotion" 20000 "qualification" 10000 "lint" 0`, `"release" 40000 "promotion" 25000 "qualification" 15000 "lint" 100`, 1))
		}
	}
	p := &Plan{release: Release{chart: ch}, choices: Choices{Namespace: "second"}}
	before, err := inputs(ch, nil, "second")
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []bool{false, true} {
		values, err := inputs(ch, map[string]any{"runPolicy": map[string]any{"enabled": policy, "namespaces": map[string]any{"second-runs": map[string]any{"cpuMilli": 1000, "memoryMi": 1024, "pods": 10, "ephemeralGi": 16}}}}, "second")
		if err != nil {
			t.Fatal(err)
		}
		p.request.Values = values
		p.nativeTuningReview, p.nativeTuningDetail = reviewNativeTuning(p, before, values)
		lines := nativeTuningDetailText(t, p)
		if strings.Join(p.nativeTuningReview, "\n") != "Native tuning: use target release defaults; see --detail." {
			t.Fatal("fresh install expands native tuning in compact review", p.nativeTuningReview)
		}
		want := []string{"Native tuning defaults: target release; arrows compare saved choices.", "PriorityClass release: 40000", "PriorityClass promotion: 25000", "PriorityClass qualification: 15000", "PriorityClass lint: 100"}
		if policy {
			want = append(want, "Scratch request/container: 1Gi", "Scratch limit/container: 8Gi")
		} else {
			want = append(want, "Scratch request/container: 2Gi", "Scratch limit/container: 16Gi")
		}
		for _, line := range want {
			if !strings.Contains(lines, line) {
				t.Fatalf("review omits %q\n%s", line, lines)
			}
		}
	}
}

func TestNativeTuningReviewReadsNumericScratchQuantities(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	values, err := inputs(ch, map[string]any{"runPolicy": map[string]any{
		"enabled":        true,
		"namespaces":     map[string]any{"second-runs": map[string]any{"cpuMilli": 1000, "memoryMi": 1024, "pods": 10, "ephemeralGi": 16}},
		"defaultRequest": map[string]any{"ephemeral-storage": 1073741824},
		"default":        map[string]any{"ephemeral-storage": 2147483648},
	}}, "second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(ch, values, "second"); err != nil {
		t.Fatal(err)
	}
	p := &Plan{release: Release{chart: ch}, choices: Choices{Namespace: "second"}}
	settings, err := nativeTuningSettings(p, values)
	if err != nil {
		t.Fatal(err)
	}
	if settings["Scratch request/container"] != "1073741824" || settings["Scratch limit/container"] != "2147483648" {
		t.Fatal("review lost native numeric scratch quantities", settings)
	}
}

func TestNativeTuningReviewReportsUnavailableOnRenderFailure(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	values, err := inputs(ch, nil, "second")
	if err != nil {
		t.Fatal(err)
	}
	broken := merge(values, map[string]any{"runPolicy": map[string]any{"enabled": true, "namespaces": map[string]any{}}})
	p := &Plan{release: Release{chart: ch}, choices: Choices{Namespace: "second"}, history: History{Deployed: Revision{Number: 1}}}
	for _, pair := range [][2]map[string]any{{broken, values}, {values, broken}} {
		compact, detail := reviewNativeTuning(p, pair[0], pair[1])
		lines := strings.Join(append(compact, detail...), "\n")
		if !strings.Contains(lines, "unavailable") || !strings.Contains(lines, "target release defaults") || strings.Contains(lines, "->") || strings.Contains(lines, "none") {
			t.Fatal("failed render advertised configuration changes", lines)
		}
	}
}

func nativeTuningDetailText(t *testing.T, p *Plan) string {
	t.Helper()
	var detail struct {
		Tuning []string `json:"native_tuning"`
	}
	if err := json.Unmarshal([]byte(strings.Join(p.Detail(), "\n")), &detail); err != nil {
		t.Fatal(err)
	}
	return strings.Join(detail.Tuning, "\n")
}
