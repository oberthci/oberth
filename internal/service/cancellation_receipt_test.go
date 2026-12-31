package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCancelReceiptOnlyOffersEscalationWhileRunning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		before, after stepmodel.RunStatus
	}{
		{stepmodel.RunQueued, stepmodel.RunQueued},
		{stepmodel.RunRunning, stepmodel.RunRunning},
		{stepmodel.RunQueued, stepmodel.RunRunning},
		{stepmodel.RunRunning, stepmodel.RunCancelled},
	} {
		t.Run(string(tc.before)+"/"+string(tc.after), func(t *testing.T) {
			f := setup(t)
			f.seed(tc.before)
			f.exec.CancelFunc = func(ctx context.Context, _ stateport.Run, _ bool) error {
				if tc.after == stepmodel.RunCancelled {
					return f.s.Finished(ctx, service.FinishedRun{RunID: runID, Status: tc.after})
				}
				r, err := f.store.native.Run(ctx, runID)
				if err != nil {
					return err
				}
				r.Status = tc.after
				f.store.native.SeedRun(r)
				return nil
			}
			out, err := f.s.Cancel(t.Context(), caller(), actionInput{ID: runID})
			want := ""
			if tc.after == stepmodel.RunRunning {
				want = "repeat cancel to skip exit handlers"
			}
			if err != nil || out.State != string(tc.after) || out.Warning != want {
				t.Fatal("cancel receipt gives escalation advice for the wrong state", out, want, err)
			}
		})
	}
}

func TestTerminateReceiptNamesFrozenResourceNamespace(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	r.Origin.WorkflowName = "run-guest"
	if err := json.Unmarshal([]byte(`{"resource_namespace":"oberth-walk"}`), &r.Admission); err != nil {
		t.Fatal(err)
	}
	f.store.native.SeedRun(r)
	for _, want := range []string{"repeat cancel to skip exit handlers", "Check for leftover resources in namespace oberth-walk.\nWorkflow: run-guest"} {
		out, err := f.s.Cancel(t.Context(), caller(), actionInput{ID: runID})
		if err != nil || out.Warning != want {
			t.Fatal("wrong cancellation advice", out, want, err)
		}
	}
}

func TestTagTerminationKeepsPublicationWarning(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	r.Ref, r.Origin.Trigger = "refs/tags/demo", model.TriggerTag
	r.Admission.ResourceNamespace = "guests"
	f.store.native.SeedRun(r)
	out, err := f.s.Cancel(t.Context(), admin(), actionInput{ID: runID, Force: true, Reason: "stop the guest"})
	if err != nil || out.Warning != "publication may be partial\nCheck for leftover resources in namespace guests." {
		t.Fatal("termination lost a warning", out, err)
	}
}
