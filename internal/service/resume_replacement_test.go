package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestFromStepReplacementReconciliationScope(t *testing.T) {
	for _, tc := range []struct {
		name                string
		cycle               int64
		native, state, want string
	}{
		{"authorized running", 1, "workflow-uid", "closed", "open"},
		{"authorized rerunning", 1, "workflow-uid", "rerunning", "open"},
		{"authorized held failure", 1, "workflow-uid", "held", "failed"},
		{"unmarked replacement", 0, "", "closed", "lost"},
		{"later marker", 2, "workflow-uid", "closed", "lost"},
		{"foreign Workflow", 1, "other-workflow", "closed", "lost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := heldFixture(t)
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
				_, err := acceptHeldDispatch(ctx, q)
				return err
			}
			h := fixtureHold(runID)
			if _, err := resumeLive(t, f, h); err != nil {
				t.Fatal(err)
			}
			h.PodUID = "fresh-pod"
			h.RestartCycle, h.NativeUID, h.State, h.OriginalExit = tc.cycle, tc.native, tc.state, 7
			if err := f.s.ReconcileHold(t.Context(), h); err != nil {
				t.Fatal(err)
			}
			r, err := f.store.Run(t.Context(), runID)
			if err != nil || r.Assistance.Cycles[0].Outcome != tc.want {
				t.Fatal(r.Assistance.Cycles, err)
			}
		})
	}
}
