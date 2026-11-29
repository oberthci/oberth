package stateport

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestScopedGenerationBeforeWake(t *testing.T) {
	for _, run := range []string{"r", "earlier"} {
		t.Run(run, func(t *testing.T) { checkGenerationBeforeWake(t, run) })
	}
}

// A woken subscriber must never observe another matching subscription (a
// shared flight) at its pre-commit generation, including later batch entries.
func checkGenerationBeforeWake(t *testing.T, waiterRun string) {
	t.Helper()
	var hub ChangeHub
	var stale atomic.Int64
	for range 200 {
		flights := make([]Subscription, 64)
		before := make([]uint64, len(flights))
		for i := range flights {
			flights[i] = hub.Subscribe(ChangeScope{Runs: []string{"r"}})
			before[i] = flights[i].Generation()
		}
		waiters := make([]Subscription, 64)
		var wg sync.WaitGroup
		for i := range waiters {
			waiters[i] = hub.Subscribe(ChangeScope{Runs: []string{waiterRun}})
			wg.Go(func() {
				<-waiters[i].C
				for j, f := range flights {
					if f.Generation() == before[j] {
						stale.Add(1)
						return
					}
				}
			})
		}
		hub.Publish([]Change{{Run: waiterRun}, {Run: "r"}})
		wg.Wait()
		for _, s := range append(flights, waiters...) {
			s.Close()
		}
	}
	t.Logf("stale joins: %d", stale.Load())
	if stale.Load() > 0 {
		t.Fatal("woken subscriber observed a stale flight generation", stale.Load())
	}
}
