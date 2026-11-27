package argojob

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingFlushSlotSharesAlreadyDueRuns(t *testing.T) {
	e, tr, m, _ := timingFixture(t)
	base := e.config.Now()
	at := base.Add(time.Second + 5*time.Millisecond)
	e.config.Now = func() time.Time { return at }
	first := e.timings.owners[tr.binding.Workflow.Name]
	first.loaded, first.changed = true, true
	first.lastFlush = base.Add(2 * time.Millisecond)
	peer := &timingOwner{binding: nativebinding.RunBinding{RunID: "peer", Workflow: nativebinding.Object{Name: "peer"}}, owner: e, loaded: true, changed: true, lastFlush: base.Add(4 * time.Millisecond), workflow: stepmodel.NativeTiming{Sequence: 1}}
	e.timings.owners["peer"] = peer
	if err := e.flushTiming(t.Context(), tr, false); err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != 0 {
		t.Fatal("receipt committed before shared coalescing slot")
	}
	at = base.Add(time.Second + 10*time.Millisecond)
	if err := e.flushTiming(t.Context(), tr, false); err != nil {
		t.Fatal(err)
	}
	if len(m.groups) != 1 || len(m.groups[0]) != 2 || first.changed || peer.changed {
		t.Fatal("due receipts did not share their bounded slot", m.groups)
	}
	first.changed = true
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != 3 {
		t.Fatal("terminal fence waited for a coalescing slot")
	}
}
