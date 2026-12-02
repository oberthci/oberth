package installer

import (
	_ "embed"
	"fmt"
	"reflect"
	"sort"
	"time"

	"sigs.k8s.io/yaml"
)

//go:embed kubelet-profile.yaml
var hostProfile string

// HostProfile returns the operator-applied kubelet drop-in, outside Helm
// ownership, preserving this measured profile's daemon reserves and Pod ceiling.
func HostProfile() string { return hostProfile }

// ReviewHost compares a captured effective configz kubeletconfig with the
// proposed profile. It neither reads a node nor changes its configuration.
func ReviewHost(effective map[string]any) []string {
	var expected map[string]any
	_ = yaml.Unmarshal([]byte(hostProfile), &expected)
	var changed []string
	for name, want := range expected {
		if name == "apiVersion" || name == "kind" {
			continue
		}
		if !reflect.DeepEqual(effective[name], want) {
			changed = append(changed, name)
		}
	}
	// This profile preserves the existing unsplit reserve, including no second
	// kube reserve. A future measured split needs a separately reviewed profile.
	if reserve, ok := effective["kubeReserved"]; ok && reserve != nil && !reflect.DeepEqual(reserve, map[string]any{}) {
		changed = append(changed, "kubeReserved")
	}
	sort.Strings(changed)
	if len(changed) == 0 {
		return []string{"Host profile matches captured effective configuration; G1/G7 still required."}
	}
	lines := []string{"Host profile differs; drained host maintenance required."}
	for _, name := range changed {
		lines = append(lines, fmt.Sprintf("Host field: %s", name))
	}
	return lines
}

// ReviewContainerdGC checks the effective scheduler plugin values captured by
// the operator. Kubelet image GC owns removal; containerd reclaims unused layers.
func ReviewContainerdGC(effective map[string]any) []string {
	expected := map[string]any{
		"pause_threshold": float64(0.02), "deletion_threshold": float64(0),
		"mutation_threshold": float64(100), "schedule_delay": "0ms", "startup_delay": "100ms",
	}
	var changed []string
	for name, want := range expected {
		if name == "schedule_delay" || name == "startup_delay" {
			text, _ := effective[name].(string)
			actual, err := time.ParseDuration(text)
			desired, _ := time.ParseDuration(want.(string))
			if err == nil && actual == desired {
				continue
			}
		}
		if !reflect.DeepEqual(effective[name], want) {
			changed = append(changed, name)
		}
	}
	sort.Strings(changed)
	if len(changed) == 0 {
		return []string{"Containerd GC matches captured effective configuration."}
	}
	lines := []string{"Containerd GC differs; review the operator-owned runtime configuration."}
	for _, name := range changed {
		lines = append(lines, "Containerd GC field: "+name)
	}
	return lines
}
