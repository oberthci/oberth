package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestUnarmedRowsDoNotHideLiveHoldLookupFailure(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries = append(r.Admission.Plan.Entries,
		admissioncontract.PlanEntry{Path: "secret", HoldRefusal: "reads a secret"})
	f.store.native.SeedRun(r)
	cause := errors.New("pods/exec access denied")
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		return nil, cause
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if !errors.Is(err, cause) || len(page.Holds) != 0 {
		t.Fatal("unarmed diagnostics hid a failed live lookup", page, err)
	}
}
