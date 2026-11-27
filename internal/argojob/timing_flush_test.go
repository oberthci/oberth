package argojob

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingCoalescesOnlyDueLoadedOwners(t *testing.T) {
	e, tr, m, _ := timingFixture(t)
	first := e.timings.owners[tr.binding.Workflow.Name]
	first.loaded, first.changed = true, true
	for i := range stateport.NativeTimingBatchLimit + 2 {
		name := fmt.Sprint("peer", i)
		e.timings.owners[name] = &timingOwner{binding: nativebinding.RunBinding{RunID: name, Workflow: nativebinding.Object{Name: name}}, owner: e, loaded: true, changed: true, workflow: stepmodel.NativeTiming{Sequence: 1}}
	}
	for name, owner := range map[string]*timingOwner{
		"recent":   {loaded: true, changed: true, lastFlush: e.config.Now()},
		"unloaded": {changed: true},
		"sealed":   {loaded: true, changed: true, sealed: true},
	} {
		owner.binding = nativebinding.RunBinding{RunID: name, Workflow: nativebinding.Object{Name: name}}
		owner.owner = e
		e.timings.owners[name] = owner
	}
	if err := e.flushTiming(t.Context(), tr, false); err != nil {
		t.Fatal(err)
	}
	if len(m.groups) != 1 || len(m.groups[0]) != stateport.NativeTimingBatchLimit {
		t.Fatal("due receipts did not share a bounded commit", m.groups)
	}
	for _, b := range m.groups[0] {
		if b.RunID == "recent" || b.RunID == "unloaded" || b.RunID == "sealed" {
			t.Fatal("ineligible owner flushed", b.RunID)
		}
	}
	if first.changed {
		t.Fatal("committed owner remains dirty")
	}

}

func TestNativeTimingGroupFailureKeepsIndependentReceipts(t *testing.T) {
	e, tr, m, _ := timingFixture(t)
	first := e.timings.owners[tr.binding.Workflow.Name]
	first.loaded, first.changed = true, true
	peer := &timingOwner{binding: nativebinding.RunBinding{RunID: "peer", Workflow: nativebinding.Object{Name: "peer"}}, owner: e, loaded: true, changed: true, workflow: stepmodel.NativeTiming{Sequence: 1}}
	e.timings.owners["peer"] = peer
	m.bulkFailure = errors.New("one binding changed")
	m.during = func() {
		e.timings.mu.Lock()
		defer e.timings.mu.Unlock()
		peer.workflow.Sequence++
		peer.changed = true
	}
	if err := e.flushTiming(t.Context(), tr, false); err != nil {
		t.Fatal(err)
	}
	if len(m.groups) != 1 || len(m.writes) != 2 || first.changed || !peer.changed {
		t.Fatal("group failure lost valid receipt or concurrent observation", len(m.groups), len(m.writes), first.changed, peer.changed)
	}
	// A terminal fence never pulls another owner into its final write.
	first.changed = true
	peer.lastFlush = e.config.Now().Add(-2 * time.Second)
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	if len(m.groups) != 1 || len(m.writes) != 3 || !peer.changed {
		t.Fatal("terminal fence flushed a peer")
	}
}

func TestNativeTimingGroupFailureFollowsCollectionOwner(t *testing.T) {
	e, tr, m, _ := timingFixture(t)
	first := e.timings.owners[tr.binding.Workflow.Name]
	first.loaded, first.changed = true, true
	peer := &timingOwner{binding: nativebinding.RunBinding{RunID: "peer", Workflow: nativebinding.Object{Name: "peer"}}, owner: e, loaded: true, changed: true}
	e.timings.owners["peer"] = peer
	m.bulkFailure = errors.New("group unavailable")
	m.failure = errors.New("write unavailable")
	m.during = func() { e.timings.mu.Lock(); peer.owner = e.collector; e.timings.mu.Unlock() }
	if err := e.flushTiming(t.Context(), tr, false); !errors.Is(err, m.failure) {
		t.Fatal("failed target acknowledged", err)
	}
	queued := make(chan string, 1)
	go func() {
		name, shutdown := e.collector.queue.Get()
		if !shutdown {
			queued <- name
			e.collector.queue.Done(name)
		}
	}()
	select {
	case name := <-queued:
		if name != timingQueueKey("peer") {
			t.Fatal("failed receipt lost its collection owner", name)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("failed receipt lost its collection owner")
	}
	if !peer.changed || !first.changed {
		t.Fatal("failed receipt lost dirty state")
	}
}
