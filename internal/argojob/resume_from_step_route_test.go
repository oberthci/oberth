package argojob

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Continuation has no SecretPush check. The initial from_step plan must
// reject a secret route even when no credential or unresolved route blocks it.
func TestFromStepRejectsSecretRouteBeforeContinuation(t *testing.T) {
	plan := admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{
		{Path: "build", HoldArmed: true, HoldEligible: true},
		{Path: "publish", SecretRoute: true},
	}}
	err := publicerr.Classify(checkFromPlan(plan, "build"))
	if err == nil || err.Reason() != reasonUnsafeRetryRoute || err.Detail != "blocked by secret route publish" {
		t.Fatalf("from_step must refuse a secret route before continuation: %v", err)
	}
}

// A credential or secret step in the plan blocks the retry from the compile
// step; the refusal names it and offers the held step's own resume, which works.
func TestFromStepRefusalNamesRouteAndOffersStepResume(t *testing.T) {
	f, q, root := execPatchRetryFixture(t)
	sweepHeldOwner(t, f, nil)
	r, err := f.runs.Run(t.Context(), q.Binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range r.Admission.Plan.Entries {
		r.Admission.Plan.Entries[i].CredentialIntent = e.Path == "setup"
		r.Admission.Plan.Entries[i].SecretRoute = e.Path == "setup" || e.Path == "other"
	}
	f.runs.SeedRun(r)
	before := heldTree(t, root, true)
	q.FromStep = "gen"
	err = f.e.HoldResume(t.Context(), q)
	checkStepResumeOffer(t, err, q)
	if after := heldTree(t, root, true); !maps.Equal(before, after) {
		t.Fatal("from_step refusal touched the held tree", changedPaths(before, after))
	}
	q.FromStep = ""
	if err = f.e.HoldResume(t.Context(), q); err != nil {
		t.Fatal("offered step-only resume refused", err)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "fixed\n"})
}

func checkStepResumeOffer(t *testing.T, err error, q HoldResumeRequest) {
	t.Helper()
	refusal := publicerr.Classify(err)
	if refusal.Reason() != reasonUnsafeRetryRoute || refusal.Detail != "blocked by credential route setup, secret route other" {
		t.Fatal("refusal does not name the blocking routes", err)
	}
	body, err := json.Marshal(refusal)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Remedy struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
			Message   string         `json:"message"`
		} `json:"remedy"`
	}
	if err = json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"id": q.Binding.RunID, "step": q.Hold.Step, "pod_uid": q.Hold.PodUID, "hold_generation": float64(q.Hold.Generation)}
	if wire.Remedy.Name != "run_resume" || !maps.Equal(wire.Remedy.Arguments, want) || wire.Remedy.Message != remedyStepOnlyResume {
		t.Fatal("refusal does not offer the step-only resume", string(body))
	}
	// The offered call has no patch argument; the message must ask for it, or
	// the step reruns on the unpatched tree that the refusal left as it was.
	if !strings.Contains(wire.Remedy.Message, "same patch") || !strings.Contains(wire.Remedy.Message, "fresh build") || len(wire.Remedy.Message) > 120 {
		t.Fatal("step-only resume does not ask for the patch again", wire.Remedy.Message)
	}
}
