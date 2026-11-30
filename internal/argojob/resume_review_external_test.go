package argojob_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
)

func TestReviewProbeRetrySecretStepsDynamic(t *testing.T) {
	in := resumeFixture(t, resumeDAG)
	in.Sealed.Plan.Entries = append(in.Sealed.Plan.Entries, admissioncontract.PlanEntry{Path: "fanout", Name: "deploy", Template: "step", Dynamic: true, SecretRoute: true})
	plan, err := argojob.PlanResume(t.Context(), in)
	t.Logf("PROBE retry plan: err=%v secret=%v remaining=%v", err, plan.SecretSteps, plan.Remaining)
	if err == nil && len(plan.SecretSteps) == 0 {
		t.Fatal("PROBE-FAIL: retry plan names no secret step although a dynamic secret step remains")
	}
}
