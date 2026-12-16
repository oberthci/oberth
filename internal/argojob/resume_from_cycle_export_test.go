package argojob

import (
	"fmt"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
)

type UpstreamCycleForTest struct{ RunID, FromStep string }

// PlanOpenUpstreamCycleForTest exercises the production planner and paused
// durable opening against either progress implementation.
func PlanOpenUpstreamCycleForTest(t *testing.T, c Config, w *wf.Workflow, selection UpstreamCycleForTest) *wf.Workflow {
	t.Helper()
	id := selection.RunID
	r, err := c.Runs.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	plan := r.Admission.Plan
	plan.Entries = slices.Clone(plan.Entries)
	for i := range plan.Entries {
		plan.Entries[i].HoldArmed, plan.Entries[i].HoldEligible = true, true
	}
	h := model.LiveHold{HeldNotice: model.HeldNotice{Step: "test", NodeID: "test"}}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, selection.FromStep, r.Admission.Templates})
	if err != nil {
		t.Fatal(err)
	}
	operation := fmt.Sprintf("cycle-%d", len(r.Assistance.Cycles))
	if err = bindUpstreamAttempts(retry, operation); err != nil {
		t.Fatal(err)
	}
	if err = newTestExecutor(t, c).openUpstreamAttempts(t.Context(), id, retry, upstreamRetry{Operation: operation}); err != nil {
		t.Fatal(err)
	}
	return retry
}
