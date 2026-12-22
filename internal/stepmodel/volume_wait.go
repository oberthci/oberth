package stepmodel

import (
	"fmt"
	"regexp"
	"strings"
)

// VolumeCapacity records only the matched node and quantities. A claim name,
// volume name and scheduler prose never form part of the public diagnosis.
type VolumeCapacity struct {
	Node        string `json:"node"`
	Resource    string `json:"resource"`
	Request     string `json:"request"`
	Allocatable string `json:"allocatable"`
}

const volumeFullReason = "volume pinned at node capacity"
const volumeNodeReason = "volume node too small"

const volumeResource = `[a-zA-Z0-9][a-zA-Z0-9_.-]*(?:/[a-zA-Z0-9][a-zA-Z0-9_.-]*)?`

var volumeResourceForm = regexp.MustCompile("^" + volumeResource + "$")
var volumeQuantity = regexp.MustCompile("^" + EvictionLimitPattern + "$")

func (v VolumeCapacity) valid() bool {
	return len(v.Node) <= 253 && dnsSubdomainForm.MatchString(v.Node) &&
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
	op, fallback := ">", volumeNodeReason
	if v.Request == v.Allocatable {
		op, fallback = "=", volumeFullReason
	}
	reason := fmt.Sprintf("%s: %s %s%s%s allocatable", v.Node, label, v.Request, op, v.Allocatable)
	if len(reason) > 40 {
		return fallback
	}
	return reason
}

// PinDetail is shared by the internal volume diagnosis and its scoped view.
func (v VolumeCapacity) PinDetail() string {
	comparison := "exceeds"
	if v.Request == v.Allocatable {
		comparison = "equals"
	}
	return fmt.Sprintf("pinned to node %s: %s request %s %s allocatable %s.", v.Node, v.Resource, v.Request, comparison, v.Allocatable)
}

var volumeReasonForm = regexp.MustCompile(`^[a-z0-9.-]+: ` + volumeResource + " " + EvictionLimitPattern + "[>=]" + EvictionLimitPattern + " allocatable$")

// VolumeWait rebuilds the summary and scoped detail from the same observation.
func VolumeWait(d *NativeDiagnostic) (reason, detail string) {
	if d == nil || d.Cause != "node" || d.Source != "pod" || len(d.VolumeCapacity) == 0 {
		return "", ""
	}
	var lines []string
	for _, v := range d.VolumeCapacity {
		if !v.valid() {
			return "", ""
		}
		lines = append(lines, "Volume "+v.PinDetail())
	}
	reason = d.VolumeCapacity[0].reason()
	if d.VolumeCapacity[0].Node != d.VolumeCapacity[len(lines)-1].Node {
		reason = volumeNodeReason
	}
	return reason, strings.Join(lines, "\n")
}
