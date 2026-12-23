package stepmodel_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBoundVolumeFactsValidateAndClone(t *testing.T) {
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", BoundVolumes: []stepmodel.BoundVolume{{Name: "work-volume", Nodes: []string{"small", "shared"}}, {Name: "cache-volume", Nodes: []string{"large", "shared"}}}}
	if reason, _ := stepmodel.VolumeWait(d); reason != "" {
		t.Fatal("overlapping affinities refused", reason)
	}
	clone := d.Clone()
	clone.BoundVolumes[1].Nodes = []string{"large"}
	if reason, detail := stepmodel.VolumeWait(clone); reason != "volumes bound to different nodes" || !strings.Contains(detail, "cache-volume") {
		t.Fatal(reason, detail)
	}
	clone.BoundVolumes[0].Nodes[0] = "mutated"
	if d.BoundVolumes[0].Nodes[0] != "small" {
		t.Fatal("cloned nodes alias input")
	}
	for _, bad := range []string{"bad\nname", "", strings.Repeat("a", 254)} {
		clone.BoundVolumes[0].Name = bad
		if reason, detail := stepmodel.VolumeWait(clone); reason != "" || detail != "" {
			t.Fatal("invalid volume trusted", reason, detail)
		}
		clone.BoundVolumes[0].Name = "work-volume"
		clone.BoundVolumes[0].Nodes = []string{bad}
		if reason, detail := stepmodel.VolumeWait(clone); reason != "" || detail != "" {
			t.Fatal("invalid node trusted", reason, detail)
		}
	}
}

func TestVolumeCapacityComparesQuantitiesAndKeepsBusyNodeInDetail(t *testing.T) {
	for _, tc := range []struct{ request, allocatable, reason, detail string }{
		{"4000m", "4", "small: CPU 4000m=4 allocatable", "equals"},
		{"4", "10", "small: CPU 4<10 allocatable", "is below"},
		{"4", "2", "small: CPU 4>2 allocatable", "exceeds"},
		{"invalid", "2", "", ""},
	} {
		d := &stepmodel.NativeDiagnostic{Cause: "node", Source: "pod", VolumeCapacity: []stepmodel.VolumeCapacity{{Node: "small", Resource: "cpu", Request: tc.request, Allocatable: tc.allocatable}}}
		reason, detail := stepmodel.VolumeWait(d)
		if reason != tc.reason || !strings.Contains(detail, tc.detail) {
			t.Fatal(tc, reason, detail)
		}
		if reason != "" && !stepmodel.NativeWait(reason) {
			t.Fatal("pin is not a current wait", reason)
		}
	}
	const node = "node-with-a-long-descriptive-host-name"
	d := &stepmodel.NativeDiagnostic{Cause: "node", Source: "pod", VolumeCapacity: []stepmodel.VolumeCapacity{{Node: node, Resource: "cpu", Request: "4", Allocatable: "10"}}}
	reason, detail := stepmodel.VolumeWait(d)
	if reason != "volume node busy" || !stepmodel.NativeWait(reason) || !strings.Contains(detail, node) {
		t.Fatal(reason, detail)
	}
}
