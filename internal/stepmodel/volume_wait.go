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

const volumeNodeReason = "volume node too small"

var volumeQuantity = regexp.MustCompile("^" + EvictionLimitPattern + "$")

func (v VolumeCapacity) valid() bool {
	return len(v.Node) <= 253 && dnsSubdomainForm.MatchString(v.Node) &&
		(v.Resource == "cpu" || v.Resource == "memory") &&
		volumeQuantity.MatchString(v.Request) && volumeQuantity.MatchString(v.Allocatable)
}

func (v VolumeCapacity) reason() string {
	label := v.Resource
	if label == "cpu" {
		label = "CPU"
	}
	reason := fmt.Sprintf("%s: %s %s>%s allocatable", v.Node, label, v.Request, v.Allocatable)
	if len(reason) > 40 {
		return volumeNodeReason
	}
	return reason
}

// PinDetail is shared by the internal volume diagnosis and its scoped view.
func (v VolumeCapacity) PinDetail() string {
	return fmt.Sprintf("pinned to node %s: %s request %s exceeds allocatable %s.", v.Node, v.Resource, v.Request, v.Allocatable)
}

var volumeReasonForm = regexp.MustCompile(`^[a-z0-9.-]+: (CPU|memory) ` + EvictionLimitPattern + ">" + EvictionLimitPattern + " allocatable$")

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
	if len(lines) > 1 {
		reason = volumeNodeReason
	}
	return reason, strings.Join(lines, "\n")
}
