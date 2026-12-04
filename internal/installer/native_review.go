package installer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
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
	old, next := nativeTuningSettings(before), nativeTuningSettings(values)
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

func nativeTuningSettings(values map[string]any) map[string]string {
	settings := map[string]string{"Run scratch request/container": "1Gi", "Run scratch limit/container": "none"}
	policy, _ := values["runPolicy"].(map[string]any)
	if policy["enabled"] == true {
		for key, field := range map[string]string{"Run scratch request/container": "defaultRequest", "Run scratch limit/container": "default"} {
			resources, _ := policy[field].(map[string]any)
			settings[key] = "none"
			if resources["ephemeral-storage"] != nil {
				settings[key] = fmt.Sprint(resources["ephemeral-storage"])
			}
		}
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
	runs, _ := values["runs"].(map[string]any)
	classes, ok := runs["priorityClasses"].(map[string]any)
	if !ok {
		classes = map[string]any{"release": 30000, "promotion": 20000, "qualification": 10000, "lint": 0}
	}
	for name, priority := range classes {
		settings["PriorityClass "+name] = fmt.Sprint(priority)
	}
	return settings
}
