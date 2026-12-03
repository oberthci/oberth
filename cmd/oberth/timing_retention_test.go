package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssemblyDailyMaintenancePrunesNativeTiming(t *testing.T) {
	f := fixtureServer(t)
	c := testComposition(t)
	c.config, c.clock = f.config, f.deps.clock
	c.health.clock = c.clock
	life := newLifecycle(t.Context(), nil)
	defer func() { archiveTestOK(t, life.stop(context.Background())) }()
	archiveTestOK(t, assemble(t.Context(), c, life, f.deps.constructors))
	db := purgeDatabaseFixture(t, c.store, c.config.DatabaseFile)
	r, _ := purgeAccepted(t, db, "timing-maintenance", false)
	archiveTestOK(t, db.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, purgeRunBinding(r)))
	r, err := db.Run(t.Context(), r.ID)
	archiveTestOK(t, err)
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	archiveTestOK(t, db.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: v}))
	archiveTestOK(t, db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	for _, part := range life.parts {
		if part.Name != "event retention" {
			continue
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		c.health.readySignal = make(chan struct{})
		close(c.health.readySignal)
		go func() { done <- part.Run(ctx) }()
		if interval := <-f.clock.Started; interval != 5*time.Minute {
			t.Fatal("initial maintenance interval", interval)
		}
		f.clock.Advance(31 * 24 * time.Hour)
		// The next ticker is installed only after the composed maintenance finishes.
		if interval := <-f.clock.Started; interval != 24*time.Hour {
			t.Fatal("daily maintenance interval", interval)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("maintenance cancellation", err)
		}
		timing, err := db.WorkflowTiming(t.Context(), r.ID)
		archiveTestOK(t, err)
		if timing.WorkflowUID != "" {
			t.Fatal("daily maintenance retained expired timing", timing)
		}
		return
	}
	t.Fatal("maintenance owner missing")
}
