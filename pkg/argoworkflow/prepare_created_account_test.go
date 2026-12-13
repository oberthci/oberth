package argoworkflow

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

// The first run of a repository creates its pipeline account, so inspection
// accepts exactly that gap. Submission still needs the created account.
func TestInspectionAcceptsThePipelineAccountSubmissionCreates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, pipeline string
		state          admissioncontract.EvidenceState
		mode           admissioncontract.Mode
		prepared, live bool
	}{
		{"created by the run", "", admissioncontract.StateCreatedByRun, admissioncontract.ModeInspect, true, false},
		{"missing evidence", "", admissioncontract.StateLiveRequired, admissioncontract.ModeInspect, true, true},
		{"another account", "forged", admissioncontract.StateCreatedByRun, admissioncontract.ModeInspect, false, false},
		{"submission", "", admissioncontract.StateCreatedByRun, admissioncontract.ModeSubmit, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := requestFor(t, simpleWorkflow())
			r.Mode, r.IdentityRequest.Mode = tc.mode, tc.mode
			hooks := identityHooks()
			hooks.VerifyIdentities = func(_ context.Context, q admissioncontract.IdentityRequest) (admissioncontract.IdentityEvidence, error) {
				return uncreatedAccountEvidence(q, tc.pipeline, tc.state), nil
			}
			prepared, err := prepareFixture(t.Context(), r, submitPolicy(), hooks)
			if (err == nil) != tc.prepared {
				t.Fatal("wrong decision", err)
			}
			if err != nil {
				requireCode(t, err, "identity")
				return
			}
			live := false
			for _, f := range prepared.View().Findings {
				live = live || f.Path == "identity" && f.Code == "live"
			}
			if live != tc.live || prepared.View().Identity.State != tc.state {
				t.Fatal("wrong identity finding", prepared.View().Findings)
			}
		})
	}
}

// uncreatedAccountEvidence names the pipeline account without a UID.
func uncreatedAccountEvidence(q admissioncontract.IdentityRequest, pipeline string, state admissioncontract.EvidenceState) admissioncontract.IdentityEvidence {
	e := admissioncontract.IdentityEvidence{Namespace: q.Namespace, Pipeline: admissioncontract.AccountEvidence{Name: q.PipelineAccount}, State: state}
	if pipeline != "" {
		e.Pipeline.Name = pipeline
	}
	if q.ResourceAccount != "" {
		e.Resource = &admissioncontract.AccountEvidence{Name: q.ResourceAccount, UID: "resource-uid"}
	}
	return e
}
