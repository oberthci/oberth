package argojob

import (
	"testing"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeTimingUnrelatedNodeCannotRecoverCoverage(t *testing.T) {
	e, tr, _, _ := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	value := owner.workflow.Clone()
	value.Sources = []stepmodel.NativeCoverage{{Source: "node", Epoch: 1, Unknown: true}}
	value.Attempts = []stepmodel.NativeAttemptTiming{{NodeID: "one", AssignedNode: "assigned", Evicted: true, ControllerFinished: new(e.config.Now())}}
	owner.workflow.Sources = value.Sources
	owner.setRow("build", value)
	owner.changed = false
	clear(owner.dirty)
	sequence := owner.workflow.Sequence
	event := argowatch.NativeObservation{Source: "node", Epoch: 1, Sequence: 1, At: e.config.Now(), Healthy: true, Synced: true,
		Object: &core.Node{ObjectMeta: meta.ObjectMeta{Name: "unrelated"}}}
	e.timings.receive(event)
	stored := owner.steps["build"]
	if owner.changed || len(owner.dirty) != 0 || owner.workflow.Sequence != sequence || stored.Sources[0].Healthy || !stored.Sources[0].Unknown {
		t.Fatal("unrelated Node repaired coverage or dirtied a receipt", stored, owner.workflow)
	}
	event.Sequence++
	event.Object = &core.Node{ObjectMeta: meta.ObjectMeta{Name: "assigned"}}
	e.timings.receive(event)
	stored = owner.steps["build"]
	if !owner.changed || !owner.dirty["build"] || !stored.Sources[0].Healthy || stored.Sources[0].Unknown {
		t.Fatal("assigned Node failed to recover its own coverage", stored)
	}
}
