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

// RunSizingChoices keeps one reviewed sizing object with the existing run cap.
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
	if _, present := contract["sizing"]; !present {
		return values, nil
	}
	runs, _ := values["runs"].(map[string]any)
	if runs["sizing"] == nil {
		return values, nil
	}
	controls, err := controlCPURequests(values, false)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(runs["sizing"])
	var sizing runSizing
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&sizing) != nil || !sizing.valid() {
		return nil, problem("run-sizing", nil)
	}
	var typical int64
	for _, cpu := range sizing.Pods {
		typical += cpu
	}
	budget := sizing.Allocatable - sizing.NonRun
	if controls.Cmp(*resource.NewMilliQuantity(budget, resource.DecimalSI)) >= 0 {
		return nil, problem("run-capacity", nil)
	}
	ceiling := (budget - controls.MilliValue()) / typical
	if ceiling < 1 {
		return nil, problem("run-capacity", nil)
	}
	chosen, err := chosenRunCeiling(runs)
	if err != nil {
		return nil, err
	}
	if chosen == 0 || int64(chosen) > ceiling {
		runs["parallel"] = int(ceiling)
	}
	return values, nil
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
	if runs["sizing"] == nil {
		return "Parallel runs: " + value + " (--parallel N)"
	}
	chosen, _ := merge(p.release.chart.Values, p.request.Values)["runs"].(map[string]any)
	return fmt.Sprintf("Parallel runs: %s (CPU sized; chosen %v; 0=no cap)", value, chosen["parallel"])
}

func chosenRunCeiling(runs map[string]any) (int, error) {
	var chosen int
	raw, _ := json.Marshal(runs["parallel"])
	if runs["parallel"] == nil || json.Unmarshal(raw, &chosen) != nil || chosen < 0 {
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
