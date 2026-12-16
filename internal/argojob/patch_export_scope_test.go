package argojob

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchExportUnavailableNeverRefusesResume(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("repair\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) { return nil, context.Canceled }
	if err := f.fold(t, h); err != nil {
		t.Fatal("export availability refused repair", err)
	}
}

func TestPatchExportIgnoresOtherStepsSecrets(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	r, _ := f.runs.Run(t.Context(), h.RunID)
	r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: "secret", Name: "secret", Template: "secret", SecretRoute: true})
	r.Admission.Grants = []admissioncontract.GrantEvidence{{Kind: "secret", Step: "secret", Path: "test/key"}}
	f.runs.SeedRun(r)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("repair\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("unrelated grant refused repair", err)
	}
	r, _ = f.runs.Run(t.Context(), h.RunID)
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	for _, step := range []string{"", h.Step} {
		got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Step: step})
		if err != nil || !strings.Contains(got.Patch, "+repair\n") {
			t.Fatal("unrelated grant refused export", step, err)
		}
	}
}

func TestPatchOnlyExportContainsOnlyCallerSubmission(t *testing.T) {
	f, q, w := pendingSubmissionFixture(t)
	o := f.pods.owners[q.Hold.PodName]
	r, _ := f.runs.Run(t.Context(), q.Binding.RunID)
	r.Admission.Plan.Entries[0].SecretRoute = true
	r.Admission.Plan.Entries[0].HoldPatchOnly = "reads a secret"
	r.Admission.Grants = []admissioncontract.GrantEvidence{{Kind: "secret", Step: r.Admission.Plan.Entries[0].Name, Path: "test/key"}}
	f.runs.SeedRun(r)
	for _, name := range []string{"b"} {
		if err := os.WriteFile(filepath.Join(o.sourceRoot(), name), []byte("invented-step-secret\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.e.foldHeldPatch(t.Context(), q, w); err != nil {
		t.Fatal("secret step refused submitted repair", err)
	}
	r, _ = f.runs.Run(t.Context(), q.Binding.RunID)
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	for _, step := range []string{"", q.Hold.Step} {
		got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Step: step})
		if err != nil || !strings.Contains(got.Patch, "+fixed\n") || strings.Contains(got.Patch, "invented-step-secret") {
			t.Fatal("workspace entered submitted export", step, err)
		}
	}
}

func TestPatchExportKeepsOtherStepsParts(t *testing.T) {
	f := newPatchFixture(t)
	dir := filepath.Join(t.TempDir(), "patches")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(dir)
	a, ra := f.hold(t, "a", f.base, nil)
	b, rb := f.hold(t, "b", f.base, nil)
	r, _ := f.runs.Run(t.Context(), a.RunID)
	r.Admission.Plan.Entries[0].SecretRoute = true
	f.runs.SeedRun(r)
	if err := os.WriteFile(filepath.Join(ra, "a"), []byte("invented secret from workspace\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var note string
	w := passedPatchWorkflow(t, f)
	// The fixture above replaces the plan; reapply the secret provenance.
	r, _ = f.runs.Run(t.Context(), a.RunID)
	r.Admission.Plan.Entries[0].SecretRoute = true
	f.runs.SeedRun(r)
	w.Status.Nodes[a.NodeID] = w.Status.Nodes["a"]
	if err := f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: a, ExportNote: func(v string) { note = v }}, w); err != nil {
		t.Fatal(err)
	}
	if note != `Step "a": `+secretCaptureReason+"." {
		t.Error("missing named export note", note)
	}
	if err := os.WriteFile(filepath.Join(rb, "b"), []byte("public repair\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, b); err != nil {
		t.Fatal(err)
	}
	r, _ = f.runs.Run(t.Context(), a.RunID)
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	cfg := f.e.config
	cfg.PatchStore = assistpatch.NewCheckpoints(dir)
	cfg.Pods, cfg.Cache = nil, nil
	f.e = newTestExecutor(t, cfg)
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err == nil || got.Patch != "" || publicerr.Classify(err).Detail != `Step "a": `+secretCaptureReason+"." {
		t.Fatal("combined export lost blocker", err)
	}
	got, err = f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Step: b.Step})
	if err != nil || !strings.Contains(got.Patch, "+public repair\n") || strings.Contains(got.Patch, "invented secret") {
		t.Fatal("safe part lost or contaminated", err)
	}
}
