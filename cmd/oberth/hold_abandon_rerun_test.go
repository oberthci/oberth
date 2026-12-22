package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPublicAbandonRerunReleasesNative(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	rows, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	h := rows[0]
	releases := 0
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		switch q.Command[1] {
		case "status":
			_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"rerunning","generation":%d,"heldSince":%[2]q,"offered_at":%[2]q,"ttl":1200,"remaining_ms":60000}`, h.Generation, h.HeldSince.Format(time.RFC3339))
			return err
		case "release":
			generation, id := publicReleaseIdentity(q.Command)
			if generation != fmt.Sprint(h.Generation) || id != "abandon" {
				t.Fatal("release lost the selected generation", q.Command)
			}
			releases++
			_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"closed","generation":%d,"operation_id":"abandon"}`, h.Generation)
			return err
		}
		return transport(ctx, q)
	}
	call, err := f.svc.PrepareRunHoldRelease(t.Context(), f.caller(), apicontract.RunHoldReleaseArgs{ID: f.run.ID, Step: h.Step, Category: "other", Reason: "source change"})
	if err != nil {
		t.Fatal(err)
	}
	_, actionErr := call(t.Context())
	cycle, err := f.owner.c.store.AssistCycle(t.Context(), stateport.HoldAction{
		RunID: f.run.ID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{Generation: h.Generation},
	})
	if err != nil || actionErr != nil || releases != 1 || cycle.Outcome != "abandoned" {
		t.Fatalf("release dispatches=%d; durable outcome=%q; action error=%v; cycle error=%v", releases, cycle.Outcome, actionErr, err)
	}
}

func publicReleaseIdentity(command []string) (generation, id string) {
	for i := 2; i+1 < len(command); i += 2 {
		switch command[i] {
		case "--generation":
			generation = command[i+1]
		case "--operation-id":
			id = command[i+1]
		}
	}
	return generation, id
}
