package stepmodel_test

import (
	"encoding/json"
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
	if reason != "volume node CPU busy" || !stepmodel.NativeWait(reason) || !strings.Contains(detail, node) {
		t.Fatal(reason, detail)
	}
}

func TestExternalVolumeCapacityJSONRetainsRefusal(t *testing.T) {
	d := &stepmodel.NativeDiagnostic{Cause: "node", Source: "pod", VolumeCapacity: []stepmodel.VolumeCapacity{{Node: "small", Resource: "memory", Request: "9280Mi", Allocatable: "9606Mi", OtherWorkloads: true}}}
	body, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var reopened stepmodel.NativeDiagnostic
	if err = json.Unmarshal(body, &reopened); err != nil {
		t.Fatal(err)
	}
	reason, detail := stepmodel.VolumeWait(&reopened)
	if reason != "volume node memory unavailable" || len(reason) > 40 || stepmodel.NativeWait(reason) || !strings.Contains(detail, "small: memory request 9280Mi of allocatable 9606Mi; other workloads hold the rest") {
		t.Fatal(reason, detail)
	}
	// Released facts without the new optional flag retain their original meaning.
	reopened = stepmodel.NativeDiagnostic{}
	body = []byte(`{"cause":"node","source":"pod","volume_capacity":[{"node":"small","resource":"cpu","request":"4","allocatable":"10"}]}`)
	if err = json.Unmarshal(body, &reopened); err != nil {
		t.Fatal(err)
	}
	reason, detail = stepmodel.VolumeWait(&reopened)
	if reason != "small: CPU 4<10 allocatable" || !strings.Contains(detail, "is below allocatable 10") {
		t.Fatal(reason, detail)
	}
}
