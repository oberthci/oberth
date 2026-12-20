package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldPickupRequiresActiveAgentRead(t *testing.T) {
	for _, kind := range []string{"list", "log"} {
		for _, role := range []string{"agent", "web", "human"} {
			t.Run(kind+"/"+role, func(t *testing.T) {
				checkHoldPickupRead(t, kind, role)
			})
		}
	}
}

func checkHoldPickupRead(t *testing.T, kind, role string) {
	t.Helper()
	f, h := pickupReadFixture(t)
	if role == "human" {
		f.store.Policies[caller().Fingerprint] = service.KeyPolicy{}
	}
	pickups := 0
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
		pickups++
		return time.Time{}, nil
	}
	f.c.Holds = holds
	f.restart(t)
	c := workerCaller()
	c.PassiveRead = role == "web"
	assertPickupRead(t, f, c, kind)
	r, err := f.store.Run(t.Context(), runID)
	want := 1
	if role != "agent" || kind == "list" {
		want = 0
	}
	if err != nil || len(r.Assistance.Cycles) != 0 || pickups != 0 || r.Origin.Assisted {
		t.Fatal("read opened a hold", r.Assistance, pickups, err)
	}
	if got := holdLogLookCount(t, f, h); got != want {
		t.Fatalf("read left %d look receipts; want %d", got, want)
	}
}

func assertPickupRead(t *testing.T, f *fixture, c apicontract.Caller, kind string) {
	t.Helper()
	if kind == "list" {
		call, err := f.s.PrepareRunHoldList(t.Context(), c, apicontract.RunHoldListArgs{ID: runID})
		out, err := execute(t.Context(), call, err)
		if err != nil || len(out.Holds) != 1 {
			t.Fatal("hold read lost rows", out, err)
		}
	} else {
		call, err := f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: "build"})
		out, err := execute(t.Context(), call, err)
		if err != nil || out.Content != "readable log" {
			t.Fatal("log read lost content", out, err)
		}
	}
}
