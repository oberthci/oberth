package argojob_test

import (
	"encoding/json"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestAssistPatchPreviewBindsPersistedSource(t *testing.T) {
	f, e := patchNative(t)
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	raw, err := json.Marshal(r.Admission)
	compositionOK(t, err)
	r.Admission = admissioncontract.PreparedView{}
	compositionOK(t, json.Unmarshal(raw, &r.Admission))
	if r.Admission.Plan.Entries[0].Template != "" {
		t.Fatal("fixture retained private plan evidence")
	}
	runs.SeedRun(r)
	page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(page.Patch, "reviewable edit") {
		t.Fatal("persisted main binding lost its held preview", page, err)
	}
	for i := range r.Admission.SourceBindings {
		r.Admission.SourceBindings[i].Template = "foreign-template"
	}
	runs.SeedRun(r)
	page, err = e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err == nil || page.Patch != "" || len(page.Metadata.Files) != 0 {
		t.Fatal("foreign template disclosed a held preview", page, err)
	}
	if f.writes != 0 || f.dispatches != 0 {
		t.Fatal("preview changed the held run", f.writes, f.dispatches)
	}
}

func TestPatchMissingRequiredMainBindingRefusesEmptyPreview(t *testing.T) {
	f, e := patchNative(t)
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.SourceBindings = nil
	r.Admission.SourceReceipt.Revision = f.request.Binding.Revision
	live := f.config.Workflows.(*fake.Workflows).Object
	sealed := r.Admission.Workflow.DeepCopy()
	for _, w := range []*wf.Workflow{live, sealed} {
		step := w.Spec.Templates[0].DAG.Tasks[0].Inline
		step.Inputs.Artifacts = []wf.Artifact{{Name: "source", Path: "/work/src"}}
	}
	r.Admission.Workflow = sealed
	runs.SeedRun(r)

	page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err == nil || publicerr.Classify(err).Reason() != assistpatch.UnavailableReason || page.Metadata.Digest != "" {
		t.Fatal("declared source with a missing binding must refuse", page, err)
	}
}
