package service

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestObservationRearmedIdentityBudget(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		t.Run(fmt.Sprint(recovery), func(t *testing.T) {
			checkObservationRearmedIdentityBudget(t, recovery)
		})
	}
}

func checkObservationRearmedIdentityBudget(t *testing.T, recovery bool) {
	t.Helper()
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	h := model.HeldNotice{RunID: "run", Step: "build", PodUID: "pod", HeldSince: now}
	identity := heldIdentity(h)
	state := observationState{Delivered: []string{identity}}
	for i := 1; i < heldIdentities; i++ {
		state.Delivered = append(state.Delivered, fmt.Sprint(i))
	}
	pending := map[string]bool{identity: true}
	for range 3 {
		rearmPendingHolds(&state, pending)
	}
	if len(state.Delivered) != heldIdentities-1 || len(state.Rearmed) != 1 {
		t.Fatal("rearming changed the identity budget", state)
	}
	if !recovery {
		h.PodUID = "new-pod"
	}
	e := holdEvaluation{Record: &stateport.ObservationRecord{Deadline: now.Add(time.Hour)}, State: &state}
	if got := accountHold(&e, h, map[string]bool{}); got != recovery {
		t.Fatal("identity budget denied recovery or admitted a new identity", got)
	}
	if state.Incomplete == recovery || len(state.Delivered)+len(state.Rearmed) != heldIdentities {
		t.Fatal("identity budget or overflow signal changed", state)
	}
}

func TestObservationRearmedOmittedWhenEmpty(t *testing.T) {
	data, err := json.Marshal(observationState{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["Rearmed"]; present {
		t.Fatal("empty recovery state changed existing observation JSON", string(data))
	}
}
