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
	for _, fault := range []string{"outage", "refusal", "write_failure"} {
		t.Run(fault, func(t *testing.T) { checkRecoveryCreationFault(t, fault) })
	}
}

func checkRecoveryCreationFault(t *testing.T, fault string) {
	t.Helper()
	f := newFixture(t)
	p := mustAdmit(t, f.new(t), f)
	accepted(t, f, p)
	f.native.FindFunc = func(context.Context, stateport.Run) (nativebinding.RunBinding, bool, error) {
		return nativebinding.RunBinding{}, false, nil
	}
	if fault == "outage" {
		native := &nativefake.Workflows{CreateError: errors.New("cluster unavailable")}
		executor := newTestExecutor(t, argojob.Config{Runs: f.runs.Store, Workflows: native})
		f.native.FindFunc = executor.Find
		f.native.CreateFunc = func(ctx context.Context, p *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
			f.creates.Add(1)
			return executor.Create(ctx, p)
		}
	} else {
		f.native.CreateFunc = func(context.Context, *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
			f.creates.Add(1)
			return nativebinding.RunBinding{}, permanentCreate("cluster policy refused")
		}
	}
	writeErr := errors.New("cannot record refusal")
	if fault == "write_failure" {
		f.runs.BeforeFail = func(context.Context, string) error { return writeErr }
	}
	err := f.new(t).Recover(t.Context())
	settled := fault == "refusal"
	if (err == nil) != (fault != "write_failure") || (fault == "write_failure" && !errors.Is(err, writeErr)) {
		t.Fatal("only read and refusal-write failures should block startup", err)
	}
	row, err := f.runs.Run(t.Context(), "r1")
	if err != nil || (row.Status == "failed") != settled || f.creates.Load() != 1 {
		t.Fatal("recovery retried or misclassified a fault", row.RunSummary, err)
	}
	if fault == "outage" {
		landedOK(t, f.new(t).Recover(t.Context()))
		row, err = f.runs.Run(t.Context(), "r1")
		landedOK(t, err)
		settled = true
	}
	if settled {
		checkSettledRecovery(t, f, fault, row)
	}
}

func checkSettledRecovery(t *testing.T, f *fixture, fault string, row stateport.Run) {
	t.Helper()
	cause := "cluster policy refused"
	if fault == "outage" {
		cause = "cluster unavailable"
	}
	if row.DisplayReason != stateport.ReasonCreateRefused || row.Detail != cause {
		t.Fatal("refusal lost its cause", row.DisplayReason, row.Detail)
	}
	if err := f.new(t).Recover(t.Context()); err != nil || f.creates.Load() != 1 {
		t.Fatal("settled refusal was submitted at the next start", err, f.creates.Load())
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
