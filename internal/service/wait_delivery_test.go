package service_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestTimeoutReauthorizesAfterFinalSnapshot(t *testing.T) {
	for _, change := range []string{"revoke", "hide-run", "narrow-scope"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkTimeoutAuthority(t, change)
			})
		})
	}
}

func checkTimeoutAuthority(t *testing.T, change string) {
	t.Helper()
	f := setup(t)
	r := f.seed("running")
	r.Origin.AssistRequested = true
	r.Origin.WorkflowName, r.Origin.WorkflowUID = "workflow", "workflow-uid"
	f.store.native.SeedRun(r)
	a := f.store.Actors[caller().Fingerprint]
	a.Scope = []string{"origin", "private"}
	f.store.Actors[a.Fingerprint] = a
	reads, deliveries := 0, 0
	f.c.Runs = stateReadHook{RunStore: f.store, read: func(ctx context.Context, id string) (stateport.RunState, error) {
		reads++
		return f.store.RunState(ctx, id)
	}}
	holds := f.c.Holds
	f.c.Holds = ports.HoldExecFuncs{AbandonFunc: holds.Abandon, ExecFunc: holds.Exec, ListFunc: func(ctx context.Context, run stateport.Run) ([]model.LiveHold, error) {
		// The shared state read has already reauthorized. Change authority while
		// rendering its final public snapshot, just before timeout delivery.
		deliveries++
		if deliveries == 2 {
			f.store.mu.Lock()
			a := f.store.Actors[caller().Fingerprint]
			switch change {
			case "revoke":
				delete(f.store.Actors, a.Fingerprint)
			case "hide-run":
				a.Scope = []string{"private"}
				f.store.Actors[a.Fingerprint] = a
			case "narrow-scope":
				a.Scope = []string{"origin"}
				f.store.Actors[a.Fingerprint] = a
			}
			f.store.mu.Unlock()
			if err := f.store.native.RecordAction(ctx, model.AuditAction{Actor: a.Identity, Action: "scope.changed", ResourceType: "key", ResourceID: a.Fingerprint}); err != nil {
				t.Fatal(err)
			}
		}
		return holds.List(ctx, run)
	}}
	f.restart(t)
	result, err := f.s.RunWait(t.Context(), caller(), viewQuery{ID: runID}, time.Second)
	if reads != 2 || deliveries != 2 {
		t.Fatalf("expected initial and timeout snapshots, got reads=%d deliveries=%d", reads, deliveries)
	}
	if err == nil || result.Run != nil {
		t.Fatalf("authority change delivered timeout snapshot: %+v, err=%v", result, err)
	}
}
