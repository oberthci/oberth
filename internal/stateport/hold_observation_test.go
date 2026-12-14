package stateport_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnconfirmedHoldOnlyBeforeFirstCycle(t *testing.T) {
	for _, tc := range []struct {
		name, step, prior     string
		status                stepmodel.RunStatus
		armed, assisted, want bool
	}{
		{name: "initial", step: "build", status: stepmodel.RunRunning, armed: true, assisted: true, want: true},
		{name: "implicit", status: stepmodel.RunRunning, armed: true, assisted: true},
		{name: "unknown step", step: "missing", status: stepmodel.RunRunning, armed: true, assisted: true},
		{name: "unarmed", step: "build", status: stepmodel.RunRunning, assisted: true},
		{name: "unassisted", step: "build", status: stepmodel.RunRunning, armed: true},
		{name: "queued", step: "build", status: stepmodel.RunQueued, armed: true, assisted: true},
		{name: "terminal", step: "build", status: stepmodel.RunFailed, armed: true, assisted: true},
		{name: "prior cycle", step: "build", prior: "build", status: stepmodel.RunRunning, armed: true, assisted: true},
		{name: "sibling cycle", step: "build", prior: "sibling", status: stepmodel.RunRunning, armed: true, assisted: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := stateport.Run{}
			r.Origin.AssistRequested = tc.assisted
			r.Status = tc.status
			r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", HoldArmed: tc.armed}}
			if tc.prior != "" {
				r.Assistance.Cycles = []model.AssistCycle{{Step: tc.prior}}
			}
			p := stateport.UnconfirmedHold(r, tc.step)
			if (p != nil) != tc.want {
				t.Fatalf("initial hold gap = %v, want %t", p, tc.want)
			}
			if p != nil && (len(p.Reason()) > 40 || len(p.Remedy()) > 120) {
				t.Fatal("hold guidance exceeds text budget", p)
			}
		})
	}
}
