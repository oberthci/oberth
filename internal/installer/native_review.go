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
	lines = append(lines, reviewNativeTuning(p, before, values)...)
	runs, _ := values["runs"].(map[string]any)
	parallel := number(runs["effectiveParallel"])
	source, _ := sourceDeliverySettings(values)
	if runs["sizing"] != nil && source != nil && source.ConcurrentRuns < parallel {
		lines = append(lines, fmt.Sprintf("Source delivery sized for %d runs, below the run cap of %d.", source.ConcurrentRuns, parallel))
	}
	return lines
}

func reviewNativeTuning(p *Plan, before, values map[string]any) []string {
	old, next := nativeTuningSettings(p, before), nativeTuningSettings(p, values)
	keys := make([]string, 0, len(old)+len(next))
	for key := range old {
		keys = append(keys, key)
	}
	for key := range next {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var lines []string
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

func nativeTuningSettings(p *Plan, values map[string]any) map[string]string {
	settings := renderedNativeTuning(p, values)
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

func renderedNativeTuning(p *Plan, values map[string]any) map[string]string {
	settings := map[string]string{"Run scratch request/container": "none", "Run scratch limit/container": "none"}
	files, _ := Render(p.release.chart, values, p.choices.Namespace)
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
	return settings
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
