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
