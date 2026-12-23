package stepmodel

import (
	"fmt"
	"k8s.io/apimachinery/pkg/api/resource"
	"regexp"
	"slices"
	"strings"
)

// BoundVolume names a verified bound volume and its eligible nodes.
type BoundVolume struct {
	Name  string   `json:"name"`
	Nodes []string `json:"nodes"`
}

// VolumeCapacity records the matched node and quantities.
type VolumeCapacity struct {
	Node           string `json:"node"`
	Resource       string `json:"resource"`
	Request        string `json:"request"`
	Allocatable    string `json:"allocatable"`
	OtherWorkloads bool   `json:"other_workloads,omitempty"`
}

const volumeBusyReason = "volume node busy"

const volumeFullReason = "volume pinned at node capacity"
const volumeNodeReason = "volume node too small"

const volumeResource = `[a-zA-Z0-9][a-zA-Z0-9_.-]*(?:/[a-zA-Z0-9][a-zA-Z0-9_.-]*)?`

var volumeResourceForm = regexp.MustCompile("^" + volumeResource + "$")
var volumeQuantity = regexp.MustCompile("^" + EvictionLimitPattern + "$")

func (v VolumeCapacity) valid() bool {
	_, requestErr := resource.ParseQuantity(v.Request)
	_, allocatableErr := resource.ParseQuantity(v.Allocatable)
	return requestErr == nil && allocatableErr == nil && len(v.Node) <= 253 && dnsSubdomainForm.MatchString(v.Node) &&
		len(v.Resource) <= 317 && volumeResourceForm.MatchString(v.Resource) &&
		volumeQuantity.MatchString(v.Request) && volumeQuantity.MatchString(v.Allocatable)
}

func (v VolumeCapacity) reason() string {
	label := v.Resource
	switch label {
	case "cpu":
		label = "CPU"
	case "ephemeral-storage":
		label = "storage"
	}
	if v.OtherWorkloads {
		reason := "volume node " + label + " unavailable"
		if len(reason) <= 40 {
			return reason
		}
		return "volume node unavailable"
	}
	op, fallback := ">", volumeNodeReason
	switch v.comparison() {
	case -1:
		op, fallback = "<", volumeBusyReason
	case 0:
		op, fallback = "=", volumeFullReason
	}
	reason := fmt.Sprintf("%s: %s %s%s%s allocatable", v.Node, label, v.Request, op, v.Allocatable)
	if len(reason) > 40 {
		short := fmt.Sprintf("volume node %s %s", label, map[string]string{"<": "busy", "=": "at capacity", ">": "too small"}[op])
		if len(short) <= 40 {
			return short
		}
		return fallback
	}
	return reason
}

// Quantities are validated before rendering; use their values, not their spelling.
func (v VolumeCapacity) comparison() int {
	request, _ := resource.ParseQuantity(v.Request)
	allocatable, _ := resource.ParseQuantity(v.Allocatable)
	return request.Cmp(allocatable)
}

// PinDetail is shared by the internal volume diagnosis and its scoped view.
func (v VolumeCapacity) PinDetail() string {
	if v.OtherWorkloads {
		return fmt.Sprintf("pinned to node %s: %s request %s of allocatable %s; other workloads hold the rest.", v.Node, v.Resource, v.Request, v.Allocatable)
	}
	comparison := "exceeds"
	switch v.comparison() {
	case -1:
		comparison = "is below"
	case 0:
		comparison = "equals"
	}
	return fmt.Sprintf("pinned to node %s: %s request %s %s allocatable %s.", v.Node, v.Resource, v.Request, comparison, v.Allocatable)
}

var volumeReasonForm = regexp.MustCompile(`^[a-z0-9.-]+: ` + volumeResource + " " + EvictionLimitPattern + "[<>=]" + EvictionLimitPattern + " allocatable$")

var volumeResourceReasonForm = regexp.MustCompile(`^volume node ` + volumeResource + ` (?:busy|at capacity|too small)$`)

// VolumeWait rebuilds the summary and scoped detail from the same observation.
func VolumeWait(d *NativeDiagnostic) (reason, detail string) {
	if d == nil || d.Cause != "node" || d.Source != "pod" {
		return "", ""
	}
	lines, conflict := boundVolumeDetail(d.BoundVolumes)
	if len(d.BoundVolumes) > 0 && lines == nil {
		return "", ""
	}
	if conflict {
		return "volumes bound to different nodes", strings.Join(lines, "\n")
	}
	if len(d.VolumeCapacity) == 0 {
		return "", ""
	}
	if len(d.BoundVolumes) == 1 {
		lines = nil
	}
	capacity := volumeCapacityDetail(d)
	if capacity == nil {
		return "", ""
	}
	lines = append(lines, capacity...)

	reason = d.VolumeCapacity[0].reason()
	if d.VolumeCapacity[0].Node != d.VolumeCapacity[len(d.VolumeCapacity)-1].Node {
		reason = volumeNodeReason
	}
	return reason, strings.Join(lines, "\n")
}

func volumeCapacityDetail(d *NativeDiagnostic) []string {
	prefix := "Volume "
	if len(d.BoundVolumes) == 1 {
		prefix += d.BoundVolumes[0].Name + " is "
	}
	var lines []string
	for _, v := range d.VolumeCapacity {
		if !v.valid() {
			return nil
		}
		lines = append(lines, prefix+v.PinDetail())
	}
	return lines
}

func boundVolumeDetail(volumes []BoundVolume) (lines []string, conflict bool) {
	var common []string
	for i, v := range volumes {
		if len(v.Name) > 253 || !dnsSubdomainForm.MatchString(v.Name) || len(v.Nodes) == 0 {
			return nil, false
		}
		for _, n := range v.Nodes {
			if len(n) > 253 || !dnsSubdomainForm.MatchString(n) {
				return nil, false
			}
		}
		lines = append(lines, "Volume "+v.Name+" is bound to nodes "+strings.Join(v.Nodes, ", ")+".")
		if i == 0 {
			common = slices.Clone(v.Nodes)
		} else {
			common = slices.DeleteFunc(common, func(n string) bool { return !slices.Contains(v.Nodes, n) })
		}
	}
	return lines, len(volumes) > 1 && len(common) == 0
}
