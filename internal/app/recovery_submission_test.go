package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRecoveryCreationFaultsDoNotLoop(t *testing.T) {
	t.Parallel()
	for _, permanent := range []bool{false, true} {
		t.Run(map[bool]string{false: "outage", true: "refusal"}[permanent], func(t *testing.T) {
			f := newFixture(t)
			p := mustAdmit(t, f.new(t), f)
			accepted(t, f, p)
			f.native.FindFunc = func(context.Context, stateport.Run) (nativebinding.RunBinding, bool, error) {
				return nativebinding.RunBinding{}, false, nil
			}
			f.native.CreateFunc = func(context.Context, *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
				f.creates.Add(1)
				if permanent {
					return nativebinding.RunBinding{}, permanentCreate("cluster policy refused")
				}
				return nativebinding.RunBinding{}, errors.New("cluster unavailable")
			}
			if err := f.new(t).Recover(t.Context()); err == nil {
				t.Fatal("creation fault hidden")
			}
			row, err := f.runs.Run(t.Context(), "r1")
			if err != nil || (row.Status == "failed") != permanent || f.creates.Load() != 1 {
				t.Fatal("recovery retried or misclassified a fault", row.RunSummary, err)
			}
		})
	}
}

func TestRecoverySubmitsCancelledAdmissionWithShutdown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := mustAdmit(t, f.new(t), f)
	accepted(t, f, p)
	f.runs.SetStop(t.Context(), "r1", "Terminate")
	native := &nativefake.Workflows{}
	e := argojob.New(argojob.Config{Runs: f.runs.Store, Workflows: native})
	t.Cleanup(e.Shutdown)
	f.native = fake.Native{CreateFunc: e.Create, FindFunc: e.Find, StopFunc: e.Stop, TerminateFunc: e.Terminate,
		BindFunc: func(context.Context, nativebinding.RunBinding) error { return nil }}
	if err := f.new(t).Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if native.Posts != 1 || native.Object == nil || native.Object.Spec.Shutdown != "Terminate" {
		t.Fatal("recovery lost the saved cancellation", native.Object)
	}
}
