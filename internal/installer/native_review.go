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
		p.nativeTuningReview, p.nativeTuningDetail = reviewNativeTuning(p, before, values)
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

func reviewNativeTuning(p *Plan, before, values map[string]any) (compact, detail []string) {
	next, err := nativeTuningSettings(p, values)
	if err != nil {
		unavailable := []string{"Native tuning: unavailable (target release defaults; render failed)."}
		return unavailable, unavailable
	}
	old := next
	// Only these inputs affect the rendered run classes and scratch defaults.
	if !reflect.DeepEqual(nativeTuningInputs(before), nativeTuningInputs(values)) {
		old, err = nativeTuningSettings(p, before)
		if err != nil {
			unavailable := []string{"Native tuning: unavailable (target release defaults; render failed)."}
			return unavailable, unavailable
		}
	}
	old = workflowTuningSettings(before, old)
	next = workflowTuningSettings(values, next)
	return formatNativeTuning(p.history.Deployed.Number > 0, old, next)
}

func formatNativeTuning(upgrade bool, old, next map[string]string) (compact, detail []string) {
	keys := make([]string, 0, len(old)+len(next))
	for key := range old {
		keys = append(keys, key)
	}
	for key := range next {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	detail = []string{"Native tuning defaults: target release; arrows compare saved choices."}
	groups := map[string][]string{}
	for _, key := range slices.Compact(keys) {
		value := nativeTuningValue(next, key, true)
		previous := nativeTuningValue(old, key, false)
		if !upgrade {
			detail = append(detail, key+": "+value)
			continue
		}
		detail = append(detail, key+": "+previous+" -> "+value)
		if previous == value {
			continue
		}
		group, suffix, _ := strings.Cut(key, " ")
		groups[group] = append(groups[group], suffix+": "+previous+" -> "+value)
	}
	for _, group := range []string{"PriorityClass", "Scratch", "Workflow"} {
		if len(groups[group]) > 0 {
			compact = append(compact, group+": "+strings.Join(groups[group], "; "))
		}
	}
	if len(compact) == 0 {
		compact = []string{"Native tuning: target release defaults; --detail shows them"}
		if upgrade {
			compact = []string{"Native tuning: unchanged; --detail shows target release defaults and choices"}
		}
	}
	return compact, detail
}

func nativeTuningValue(settings map[string]string, key string, target bool) string {
	if value, present := settings[key]; present {
		return value
	}
	if target && strings.HasPrefix(key, "PriorityClass ") {
		return "removed (class retained)"
	}
	return "unset"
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
	settings := map[string]string{"Scratch request/container": "none", "Scratch limit/container": "none"}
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
				settings["Scratch "+label+"/container"] = fmt.Sprint(quantity)
			}
		}
	}
}
