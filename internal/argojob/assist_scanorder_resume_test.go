package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestHoldResumePendingReleasePrecedesConflictingPreview(t *testing.T) {
	p := restartPatch(t) // A prior accepted fix is already sealed.
	f := p.live
	f.accepted = false
	f.request.Hold.Generation = 2
	transport := f.pods.ExecFunc
	var operations []string
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if op := q.Command[1]; op == "preview" {
			operations = append(operations, op)
			capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{"fix": {Before: (assistpatch.File{Data: []byte("C\n")}).Stamp(), File: assistpatch.File{Data: []byte("conflicting fix\n")}}}}
			if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
				return err
			}
			generation, id := frameIdentity(q.Command)
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"generation\":%d,\"operation_id\":%q}\n", generation, id)
			return err
		}
		if q.Command[1] == "status" {
			return actionableTransport(f, 2)(ctx, q)
		}
		operations = append(operations, q.Command[1])
		return transport(ctx, q)
	}
	// Verify that this exact preview really conflicts through HoldResume first.
	err := p.executor.HoldResume(t.Context(), f.request)
	if publicerr.Classify(err).Reason() != "patch conflicts with earlier fix" || !reflect.DeepEqual(operations, []string{"preview"}) {
		t.Fatal("fixture did not offer a conflicting preview", err, operations)
	}
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	h := f.request.Hold
	compositionOK(t, owner.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Category: "infra", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}))
	operations = nil
	writes, dispatches := f.writes, f.dispatches
	err = p.executor.HoldResume(t.Context(), f.request)
	if publicerr.Classify(err).Reason() != "hold release pending" || len(operations) != 0 || f.writes != writes || f.dispatches != dispatches {
		t.Fatal("pending release lost precedence over conflicting preview", err, operations, f.writes, f.dispatches)
	}
	after, err := owner.Run(t.Context(), r.ID)
	compositionOK(t, err)
	if !reflect.DeepEqual(r.Assistance.Patch, after.Assistance.Patch) {
		t.Fatal("pending release changed accepted patch")
	}
}
