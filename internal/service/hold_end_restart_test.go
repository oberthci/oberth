package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldEndAuditCarriesContainerRestart(t *testing.T) {
	for _, outcome := range []string{"released", "resumed"} {
		t.Run(outcome, func(t *testing.T) {
			f, db, h := observationHoldFixture(t)
			h.RestartCount = 1
			h.RemainingMS = 1200000
			f.holds.setLive(runID, []model.LiveHold{h})
			endHoldAction(t, f, h, outcome)
			r, err := db.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			q := stateport.HoldAction{RunID: r.ID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
			for _, restart := range []int32{0, 1, 2} {
				q.Cycle.RestartCount = restart
				recorded, err := db.HoldEndRecorded(t.Context(), q)
				if err != nil || recorded != (restart == 1) {
					t.Fatal("service end intent lost the native attempt", restart, recorded, err)
				}
			}
		})
	}
}
