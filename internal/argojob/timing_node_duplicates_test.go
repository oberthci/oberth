package argojob

import (
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
	"time"
)

func TestNativeTimingNodeDuplicateDoesNotDirtyReceipt(t *testing.T) {
	e, owner, value := indexedTiming(t)
	value.Attempts[0].EvictionResource = "memory_pressure"
	owner.setRow("build", value)
	event := nodeReceiptEvent(e, 1)
	first := event.Object.(*core.Node)
	first.UID = "node-uid"
	first.Status.Conditions = []core.NodeCondition{{Type: core.NodeMemoryPressure, Status: core.ConditionTrue, LastTransitionTime: meta.NewTime(e.config.Now().Add(-time.Second))}}
	e.timings.receive(event)
	// The bounded row may omit historical causes while retaining this attempt.
	// A duplicate resync must not reintroduce evidence already omitted by budget.
	bounded := owner.steps["build"].Clone()
	bounded.Causes = nil
	owner.setRow("build", bounded)
	owner.changed = false
	clear(owner.dirty)
	sequence := owner.workflow.Sequence
	event.Sequence = 3
	node := event.Object.(*core.Node).DeepCopy()
	node.ResourceVersion = "new-heartbeat"
	node.Status.Conditions[0].LastHeartbeatTime = meta.Now()
	event.Object = node
	e.timings.receive(event)
	if owner.changed || len(owner.dirty) != 0 || owner.workflow.Sequence != sequence {
		t.Fatal("duplicate Node observation dirtied a durable receipt")
	}
	event.Sequence = 2
	node.UID = "stale-replacement"
	e.timings.receive(event)
	if owner.changed || owner.nodes[node.Name].sequence != 3 {
		t.Fatal("duplicate failed to advance its in-memory ordering watermark")
	}
	event.Sequence = 4
	e.timings.receive(event)
	fingerprint, err := argowatch.NodeFactsFingerprint(node)
	if err != nil || owner.nodes[node.Name].fingerprint != fingerprint {
		t.Fatal("Node replacement was suppressed", err)
	}
}

func TestNativeTimingNodeNewAttemptNeedsFreshFacts(t *testing.T) {
	e, owner, value := indexedTiming(t)
	owner.setRow("build", value)
	event := nodeReceiptEvent(e, 1)
	node := event.Object.(*core.Node)
	node.UID = "node-uid"
	transition := e.config.Now().Add(time.Second)
	node.Status.Conditions = []core.NodeCondition{{Type: core.NodeMemoryPressure, Status: core.ConditionTrue, LastTransitionTime: meta.NewTime(transition)}}
	e.timings.receive(event)
	next := owner.steps["build"].Clone()
	next.Attempts[0].ControllerFinished = new(transition.Add(time.Second))
	next.Attempts[0].EvictionResource = "memory_pressure"
	owner.setRow("build", next)
	owner.changed = false
	clear(owner.dirty)
	event.Sequence++
	e.timings.receive(event)
	if !owner.changed || !owner.dirty["build"] {
		t.Fatal("new attempt finish time reused stale Node interpretation")
	}
	found := false
	for _, cause := range owner.steps["build"].Causes {
		if cause.Cause == "memory_pressure" {
			found = true
		}
	}
	if !found {
		t.Fatal("unchanged Node did not diagnose newly eligible attempt", owner.steps["build"])
	}
}

func TestNativeTimingNodeReconnectNeedsFreshFacts(t *testing.T) {
	e, owner, value := indexedTiming(t)
	owner.setRow("build", value)
	event := nodeReceiptEvent(e, 1)
	e.timings.receive(event)
	e.timings.receive(argowatch.NativeObservation{Source: "node", Epoch: 1, Sequence: 2, At: e.config.Now(), Healthy: false})
	owner.changed = false
	clear(owner.dirty)
	event.Sequence = 3
	e.timings.receive(event)
	row := owner.steps["build"]
	if !owner.changed || !owner.dirty["build"] {
		t.Fatal("same Node did not recover after source break")
	}
	for _, source := range row.Sources {
		if source.Source == "node" && (!source.Healthy || source.Unknown) {
			t.Fatal("source coverage not recovered", source)
		}
	}
	event.Epoch = 2
	event.Sequence = 4
	owner.changed = false
	clear(owner.dirty)
	e.timings.receive(event)
	if !owner.changed {
		t.Fatal("new source epoch reused old Node fingerprint")
	}
}

func TestNativeTimingNodeConditionOverflowIsReobserved(t *testing.T) {
	e, owner, value := indexedTiming(t)
	value.Attempts[0].EvictionResource = "memory_pressure"
	owner.setRow("build", value)
	event := nodeReceiptEvent(e, 1)
	node := event.Object.(*core.Node)
	node.UID = "node-uid"
	for _, kind := range []core.NodeConditionType{core.NodeReady, core.NodeDiskPressure, core.NodePIDPressure, core.NodeReady, core.NodeMemoryPressure} {
		node.Status.Conditions = append(node.Status.Conditions, core.NodeCondition{Type: kind, Status: core.ConditionFalse, LastTransitionTime: meta.NewTime(e.config.Now().Add(-time.Second))})
	}
	e.timings.receive(event)
	owner.changed = false
	clear(owner.dirty)
	next := node.DeepCopy()
	next.Status.Conditions[4].Status = core.ConditionTrue
	event.Sequence++
	event.Object = next
	e.timings.receive(event)
	found := false
	for _, cause := range owner.steps["build"].Causes {
		if cause.Cause == "memory_pressure" {
			found = true
		}
	}
	if !found || !owner.changed || !owner.dirty["build"] {
		t.Fatal("fingerprint suppressed changed evidence beyond cache projection")
	}
}
