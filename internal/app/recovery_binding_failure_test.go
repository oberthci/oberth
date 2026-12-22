package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRecoveryOwnedWorkflowBindingRefusalRemainsRecoverable(t *testing.T) {
	f := newFixture(t)
	s := f.new(t)
	p := mustAdmit(t, s, f)
	accepted(t, f, p)
	cause := &nativebinding.Refusal{}
	f.native.FindFunc = func(context.Context, stateport.Run) (nativebinding.RunBinding, bool, error) {
		return nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: "runs", Name: nativebinding.WorkflowName("r1"), UID: "live-uid"}}, false, cause
	}
	writes := 0
	f.runs.BeforeFail = func(context.Context, string) error { writes++; return nil }
	err := f.new(t).Recover(t.Context())
	row, readErr := f.runs.Run(t.Context(), "r1")
	landedOK(t, readErr)
	if !errors.Is(err, cause) || writes != 0 || row.Status != stepmodel.RunQueued || f.creates.Load() != 0 {
		t.Fatal("owned Workflow was abandoned after binding refusal", row.RunSummary, writes, err)
	}
}
