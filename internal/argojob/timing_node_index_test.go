package argojob

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func indexedTiming(t *testing.T) (*Executor, *timingOwner, stepmodel.NativeTiming) {
	t.Helper()
	e, tr, _, _ := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	value := owner.workflow.Clone()
	value.Sources = []stepmodel.NativeCoverage{{Source: "node", Epoch: 1, Unknown: true}}
	value.Attempts = []stepmodel.NativeAttemptTiming{{NodeID: "one", AssignedNode: "assigned", Evicted: true, ControllerFinished: new(e.config.Now())}}
	return e, owner, value
}

func nodeReceiptEvent(e *Executor, sequence uint64) argowatch.NativeObservation {
	return argowatch.NativeObservation{Source: "node", Epoch: 1, Sequence: sequence, At: e.config.Now(), Healthy: true, Synced: true,
		Object: &core.Node{ObjectMeta: meta.ObjectMeta{Name: "assigned"}}}
}

func TestNativeTimingNodeCallbackVisitsOnlyLinkedOwners(t *testing.T) {
	e, owner, value := indexedTiming(t)
	owner.setRow("build", value)
	calls := 0
	other := &Executor{config: e.config, queue: e.queue, timings: e.timings}
	other.config.Now = func() time.Time { calls++; return time.Time{} }
	for i := range 100 {
		name := string(rune('a'+i)) + "-unrelated"
		e.timings.owners[name] = &timingOwner{owner: other, until: e.config.Now().Add(time.Hour)}
	}
	e.timings.receive(nodeReceiptEvent(e, 1))
	if calls != 0 || !owner.dirty["build"] || !owner.steps["build"].Sources[0].Healthy {
		t.Fatal("Node receipt visited unrelated owners or lost its linked owner", calls, owner.steps)
	}
}

func TestNativeTimingNodeLinksRetainLastStepAndRelease(t *testing.T) {
	e, owner, value := indexedTiming(t)
	owner.setRow("first", value)
	owner.setRow("second", value)
	owner.setRow("first", owner.workflow.Clone())
	e.timings.receive(nodeReceiptEvent(e, 1))
	if !owner.dirty["second"] || owner.dirty["first"] {
		t.Fatal("replacing one step removed another step's Node link", owner.dirty)
	}
	owner.setRow("second", owner.workflow.Clone())
	owner.changed = false
	clear(owner.dirty)
	e.timings.receive(nodeReceiptEvent(e, 2))
	if owner.changed || len(e.timings.nodes) != 0 || len(owner.nodes) != 0 {
		t.Fatal("last Node link survived its retained attempts", owner.nodes)
	}
}

func TestNativeTimingRecoveryRebuildsNodeLinks(t *testing.T) {
	e, owner, value := indexedTiming(t)
	value.Process = "previous"
	owner.restore(value, map[string]stepmodel.NativeTiming{"build": value})
	e.timings.receive(nodeReceiptEvent(e, 1))
	if !owner.steps["build"].Sources[0].Healthy {
		t.Fatal("restored GC receipt did not receive its linked Node")
	}
	e.releaseTiming(owner)
	if len(e.timings.nodes) != 0 {
		t.Fatal("released owner retained Node links")
	}
}

func TestNativeTimingRebindingCannotResurrectOldNodeLinks(t *testing.T) {
	e, owner, value := indexedTiming(t)
	owner.setRow("build", value)
	next := owner.binding
	next.Workflow.UID = "replacement"
	e.timings.attach(e, next, owner.plan)
	owner.setRow("build", value)
	owner.closeTiming(e.config.Now())
	if len(e.timings.nodes) != 0 || e.timings.owners[next.Workflow.Name] == owner {
		t.Fatal("replaced owner survived in the Node index")
	}
}
