package argojob_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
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
