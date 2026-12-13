package main

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMaintenanceIgnoresEndedRunHoldsFromOldServer(t *testing.T) {
	for _, command := range []string{"upgrade", "rollback"} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunCancelled, stepmodel.RunFailed, stepmodel.RunPassed} {
			t.Run(command+"/"+string(status), func(t *testing.T) {
				bindings := endedMaintenanceBindings(status)
				// These are the existing v0.30.51 list fields; no new API is needed.
				bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(context.Context) (apicontract.HoldPage, error) {
					t.Error("an ended run's helper must not be consulted")
					return apicontract.HoldPage{}, nil
				}}
				code, diagnostic := runHeldMaintenance(t, command, bindings)
				if code != 0 {
					t.Fatal("ended run's hold blocked maintenance", code, diagnostic)
				}
			})
		}
	}
}

func TestMaintenanceUnknownLiveHoldStillBlocks(t *testing.T) {
	for _, command := range []string{"upgrade", "rollback"} {
		code, diagnostic := runHeldMaintenance(t, command, endedMaintenanceBindings(stepmodel.RunRunning))
		if code != 1 || !strings.Contains(diagnostic, "oberth run hold release") || strings.Contains(diagnostic, "kubectl") {
			t.Fatal("unknown wanted hold lost its released advice", command, code, diagnostic)
		}
	}
}

func endedMaintenanceBindings(status stepmodel.RunStatus) apicontract.Bindings {
	bindings := maintenanceTextBindings(1)
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "held-run", Status: status}}}}}
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{PodUID: "held-pod", Step: "build"}, PodName: "held-pod", AvailabilityUnknown: true}}}}
	return bindings
}
