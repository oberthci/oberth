package installer

import (
	"fmt"
	"reflect"
	"slices"
)

func egressMode(values map[string]any) string {
	if settingText(values, "policies", "egress") != "on" {
		return "allow all traffic"
	}
	network, _ := values["egressNetwork"].(map[string]any)
	if network["version"] == nil {
		return "deny link-local IPs"
	}
	if settingText(values, "policies", "internet") == "on" {
		return "allow internet, block internal"
	}
	return "listed peers only"
}

func reviewEgress(p *Plan, values map[string]any) []string {
	next := egressMode(values)
	before := egressMode(p.history.Deployed.Values)
	if p.history.Deployed.Number > 0 && before != next {
		next = before + " -> " + next
	}
	lines := []string{"Run egress: " + next + " (--no-egress)."}
	if len(lines[0])+len(" Enforce NetworkPolicy.") <= 80 {
		lines[0] += " Enforce NetworkPolicy."
	} else {
		lines = append(lines, "Egress requires NetworkPolicy enforcement.")
	}
	policy, _ := values["policies"].(map[string]any)
	previous, _ := p.history.Deployed.Values["policies"].(map[string]any)
	entries, _ := policy["allow"].([]any)
	old, _ := previous["allow"].([]any)
	if p.history.Deployed.Number > 0 && (len(entries) != 0 || len(old) != 0) && !reflect.DeepEqual(entries, old) {
		lines = append(lines, fmt.Sprintf("Egress allowances: %d -> %d; review the destinations below.", len(old), len(entries)))
	}
	for _, entry := range entries {
		value, _ := entry.(map[string]any)
		target := value["cidr"]
		if ns, ok := value["namespace"].(string); ok {
			target = "namespace " + ns
			if reservedNamespace(ns) || slices.Contains([]string{p.choices.Namespace, p.choices.PipelineNamespace}, ns) {
				lines = append(lines, "WARNING: protected namespace; this network exception applies to every run.",
					"Resource capability restrictions do not block network access.")
			}
		}
		lines = append(lines, fmt.Sprintf("Egress allow: %v %v/%v", target, value["protocol"], value["port"]))
	}
	return lines
}
