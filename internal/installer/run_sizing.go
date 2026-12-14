package installer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// runSizing is a frozen single-node snapshot. Each entry is an effective Pod
// CPU request in one typical concurrent run shape, including executor, helpers,
// init maxima and overhead. NonRun excludes the controls counted from the chart.
type runSizing struct {
	Allocatable int64   `json:"allocatableMilliCPU"`
	NonRun      int64   `json:"nonRunMilliCPU"`
	Pods        []int64 `json:"typicalPodMilliCPU"`
}

// RunSizingChoices keeps one reviewed sizing object with an optional native override.
// A null choice removes sizing; it never invents measurements for missing data.
func RunSizingChoices(raw string) (map[string]any, error) {
	var sizing *runSizing
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	if len(raw) > 4096 || d.Decode(&sizing) != nil || d.Decode(new(any)) != io.EOF || sizing != nil && !sizing.valid() {
		return nil, problem("run-sizing", nil)
	}
	var value any
	_ = json.Unmarshal([]byte(raw), &value)
	if object, ok := value.(map[string]any); ok {
		for _, key := range []string{"allocatableMilliCPU", "nonRunMilliCPU", "typicalPodMilliCPU"} {
			if object[key] == nil {
				return nil, problem("run-sizing", nil)
			}
		}
	}
	return map[string]any{"runs": map[string]any{"sizing": value}}, nil
}

func (s runSizing) valid() bool {
	if s.Allocatable < 1 || s.Allocatable > 1000000 || s.NonRun < 0 || s.NonRun > 1000000 || len(s.Pods) < 1 || len(s.Pods) > 110 {
		return false
	}
	for _, cpu := range s.Pods {
		if cpu < 1 || cpu > 1000000 {
			return false
		}
	}
	return true
}

func sizedRunValues(values map[string]any, declared any) (map[string]any, error) {
	contract, _ := declared.(map[string]any)
	runs, _ := values["runs"].(map[string]any)
	if _, present := contract["sizing"]; !present {
		historicalRunDefault(runs, contract)
		return values, nil
	}
	if runs == nil {
		return nil, problem("choices", nil)
	}
	chosen, err := chosenRunParallel(runs)
	if err != nil {
		return nil, err
	}
	ceiling := 4
	if runs["sizing"] != nil {
		ceiling, err = runCPUCeiling(values, runs["sizing"])
		if err != nil {
			return nil, err
		}
	}
	effective := chosen
	if runs["parallel"] == nil {
		effective = ceiling
	}
	if _, automatic := contract["effectiveParallel"]; automatic {
		runs["effectiveParallel"] = effective
	} else {
		// Historical charts used the selected value as a ceiling. Preserve their
		// recorded contract for backup/rollback rather than injecting a new field.
		runs["parallel"] = historicalRunCeiling(effective, ceiling, runs["sizing"] != nil)
	}
	return values, nil
}

// Legacy sized choices at or above the CPU ceiling selected automatic capacity.
func migrateSizedParallel(values map[string]any, defaults map[string]any) map[string]any {
	contract, _ := defaults["runs"].(map[string]any)
	runs, _ := values["runs"].(map[string]any)
	if _, current := contract["effectiveParallel"]; !current || runs["sizing"] == nil || runs["effectiveParallel"] != nil || runs["parallel"] == nil {
		return values
	}
	chosen, err := chosenRunParallel(runs)
	ceiling, ceilingErr := runCPUCeiling(merge(defaults, values), runs["sizing"])
	if err != nil || ceilingErr != nil || chosen != 0 && chosen < ceiling {
		return values
	}
	return merge(values, map[string]any{"runs": map[string]any{"parallel": nil}})
}

func reviewHistoricalRunSizing(values, stored map[string]any) {
	previous, _ := stored["runs"].(map[string]any)
	if previous["sizing"] == nil || previous["effectiveParallel"] != nil {
		return
	}
	ceiling, err := runCPUCeiling(values, previous["sizing"])
	if err != nil {
		return
	}
	runs, _ := values["runs"].(map[string]any)
	runs["effectiveParallel"] = historicalRunCeiling(number(previous["parallel"]), ceiling, true)
}

func historicalRunDefault(runs, contract map[string]any) {
	if runs != nil && runs["parallel"] == nil && contract["parallel"] != nil {
		runs["parallel"] = contract["parallel"]
	}
}

func historicalRunCeiling(chosen, ceiling int, sized bool) int {
	if sized && (chosen == 0 || chosen > ceiling) {
		return ceiling
	}
	return chosen
}

func runCPUCeiling(values map[string]any, value any) (int, error) {
	controls, err := controlCPURequests(values, false)
	if err != nil {
		return 0, err
	}
	raw, _ := json.Marshal(value)
	var sizing runSizing
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&sizing) != nil || !sizing.valid() {
		return 0, problem("run-sizing", nil)
	}
	var typical int64
	for _, cpu := range sizing.Pods {
		typical += cpu
	}
	budget := sizing.Allocatable - sizing.NonRun
	if controls.Cmp(*resource.NewMilliQuantity(budget, resource.DecimalSI)) >= 0 {
		return 0, problem("run-capacity", nil)
	}
	ceiling := (budget - controls.MilliValue()) / typical
	if ceiling < 1 {
		return 0, problem("run-capacity", nil)
	}
	return int(ceiling), nil
}

func controlCPURequests(values map[string]any, floors bool) (resource.Quantity, error) {
	argo, _ := values["argoNative"].(map[string]any)
	controller, _ := argo["controller"].(map[string]any)
	store, _ := values["storeNative"].(map[string]any)
	server, _ := store["server"].(map[string]any)
	secretStore, _ := values["secretStore"].(map[string]any)
	parts := []struct {
		value    any
		cpu, mem string
	}{{values["resources"], "250m", "1Gi"}, {controller["resources"], "100m", "512Mi"}}
	if secretStore["bundled"] != false {
		parts = append(parts, struct {
			value    any
			cpu, mem string
		}{server["resources"], "50m", "128Mi"})
	}
	var total resource.Quantity
	for _, part := range parts {
		raw, _ := json.Marshal(part.value)
		var resources corev1.ResourceRequirements
		if json.Unmarshal(raw, &resources) != nil || !validResourceChoices(resources) || floors && (resources.Requests.Cpu().Cmp(resource.MustParse(part.cpu)) < 0 || resources.Requests.Memory().Cmp(resource.MustParse(part.mem)) < 0) {
			return resource.Quantity{}, problem("control-resources", nil)
		}
		total.Add(*resources.Requests.Cpu())
	}
	return total, nil
}

func reviewRunSizing(p *Plan, values map[string]any, value string) string {
	runs, _ := values["runs"].(map[string]any)
	selected, _ := p.choices.Values["runs"].(map[string]any)
	_, explicit := selected["parallel"]
	if p.choices.Parallel != nil || explicit {
		return "Parallel runs: " + value + " (--parallel)"
	}
	chosen, _ := p.request.Values["runs"].(map[string]any)
	if chosen["parallel"] != nil {
		return "Parallel runs: " + value + " (saved choice)"
	}
	previous, _ := p.history.Choices.Values["runs"].(map[string]any)
	if previous["parallel"] != nil {
		return "Parallel runs: " + value + " (saved default, now auto)"
	}
	if runs["sizing"] == nil {
		return "Parallel runs: " + value + " (fallback; --parallel auto)"
	}
	return fmt.Sprintf("Parallel runs: %s; the limit is calculated from available CPU.", value)
}

func chosenRunParallel(runs map[string]any) (int, error) {
	var chosen int
	raw, _ := json.Marshal(runs["parallel"])
	if json.Unmarshal(raw, &chosen) != nil || chosen < 0 {
		return 0, problem("parallel", nil)
	}
	return chosen, nil
}

// Historical reads and rollback retain their recorded resource choices. Floors
// apply only when reviewing an install or upgrade of a chart that declares them.
func reviewControlFloors(r Release, c Choices, values map[string]any) error {
	contract, _ := r.chart.Values["runs"].(map[string]any)
	if _, present := contract["sizing"]; !present || c.keepAdministrator {
		return nil
	}
	_, err := controlCPURequests(values, true)
	return err
}
