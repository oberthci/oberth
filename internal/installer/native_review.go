package installer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"helm.sh/helm/v3/pkg/releaseutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
)

func reviewNativeChoices(p *Plan, values map[string]any) []string {
	before, _ := inputs(p.release.chart, p.history.Choices.Values, p.choices.Namespace)
	var lines []string
	for _, name := range []string{"resources", "argoNative", "storeNative", "runPolicy"} {
		old, next := before[name], values[name]
		if name == "argoNative" || name == "storeNative" {
			old = nativeResourceChoices(name, old)
			next = nativeResourceChoices(name, next)
		}
		if !reflect.DeepEqual(old, next) {
			raw, _ := json.Marshal(next)
			lines = append(lines, fmt.Sprintf("Native %s: %s; qualify and roll out at drain.", name, raw))
		}
	}
	// The same immutable plan is reviewed again when upgrade metadata is added.
	if p.nativeTuningReview == nil {
		p.nativeTuningReview = reviewNativeTuning(p, before, values)
	}
	lines = append(lines, p.nativeTuningReview...)
	runs, _ := values["runs"].(map[string]any)
	parallel := number(runs["effectiveParallel"])
	source, _ := sourceDeliverySettings(values)
	if runs["sizing"] != nil && source != nil && source.ConcurrentRuns < parallel {
		lines = append(lines, fmt.Sprintf("Source delivery sized for %d runs, below the run cap of %d.", source.ConcurrentRuns, parallel))
	}
	return lines
}

func reviewNativeTuning(p *Plan, before, values map[string]any) []string {
	next, err := nativeTuningSettings(p, values)
	if err != nil {
		return []string{"Native tuning: unavailable (target release defaults; render failed)."}
	}
	old := next
	// Only these inputs affect the rendered run classes and scratch defaults.
	if !reflect.DeepEqual(nativeTuningInputs(before), nativeTuningInputs(values)) {
		old, err = nativeTuningSettings(p, before)
		if err != nil {
			return []string{"Native tuning: unavailable (target release defaults; render failed)."}
		}
	}
	old = workflowTuningSettings(before, old)
	next = workflowTuningSettings(values, next)
	keys := make([]string, 0, len(old)+len(next))
	for key := range old {
		keys = append(keys, key)
	}
	for key := range next {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	lines := []string{"Native tuning defaults: target release; arrows compare saved choices."}
	for _, key := range slices.Compact(keys) {
		value, present := next[key]
		if !present {
			value = "unset"
			if strings.HasPrefix(key, "PriorityClass ") {
				value = "removed (class retained)"
			}
		}
		if p.history.Deployed.Number > 0 && old[key] != value {
			value = old[key] + " -> " + value
		}
		lines = append(lines, key+": "+value)
	}
	return lines
}

func nativeTuningInputs(values map[string]any) map[string]any {
	runs, _ := values["runs"].(map[string]any)
	return map[string]any{"priorityClasses": runs["priorityClasses"], "runPolicy": values["runPolicy"], "pipeline": values["pipeline"]}
}

func workflowTuningSettings(values map[string]any, rendered map[string]string) map[string]string {
	settings := make(map[string]string, len(rendered)+3)
	for key, value := range rendered {
		settings[key] = value
	}
	argo, _ := values["argoNative"].(map[string]any)
	controller, _ := argo["controller"].(map[string]any)
	defaults, _ := controller["workflowDefaults"].(map[string]any)
	spec, _ := defaults["spec"].(map[string]any)
	ttl, _ := spec["ttlStrategy"].(map[string]any)
	for name, seconds := range ttl {
		settings["Workflow TTL "+name] = fmt.Sprint(seconds)
	}
	raw, _ := json.Marshal(spec["podGC"])
	settings["Workflow podGC"] = string(raw)
	if spec["podGC"] == nil {
		settings["Workflow podGC"] = "off; archive handoff"
	}
	return settings
}

func nativeTuningSettings(p *Plan, values map[string]any) (map[string]string, error) {
	settings := map[string]string{"Run scratch request/container": "none", "Run scratch limit/container": "none"}
	files, err := Render(p.release.chart, values, p.choices.Namespace)
	if err != nil {
		return nil, err
	}
	prefix := "oberth-run-" + p.choices.Namespace + "-"
	pipeline, _ := values["pipeline"].(map[string]any)
	for _, file := range files {
		for _, raw := range releaseutil.SplitManifests(file) {
			var object unstructured.Unstructured
			if kyaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096).Decode(&object) != nil {
				continue
			}
			recordNativeTuning(settings, object, prefix, fmt.Sprint(pipeline["namespace"]))
		}
	}
	return settings, nil
}

func recordNativeTuning(settings map[string]string, object unstructured.Unstructured, prefix, namespace string) {
	switch object.GetKind() {
	case "PriorityClass":
		if strings.HasPrefix(object.GetName(), prefix) {
			settings["PriorityClass "+strings.TrimPrefix(object.GetName(), prefix)] = fmt.Sprint(object.Object["value"])
		}
	case "LimitRange":
		if object.GetNamespace() == namespace {
			limits, _, _ := unstructured.NestedSlice(object.Object, "spec", "limits")
			recordScratchDefaults(settings, limits)
		}
	}
}

func recordScratchDefaults(settings map[string]string, limits []any) {
	for _, item := range limits {
		limit, _ := item.(map[string]any)
		if limit["type"] != "Container" {
			continue
		}
		for label, field := range map[string]string{"request": "defaultRequest", "limit": "default"} {
			quantity, found, _ := unstructured.NestedFieldNoCopy(limit, field, "ephemeral-storage")
			if found {
				settings["Run scratch "+label+"/container"] = fmt.Sprint(quantity)
			}
		}
	}
}
