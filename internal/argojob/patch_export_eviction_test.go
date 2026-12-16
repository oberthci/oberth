package argojob

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchExportEvictionKeepsRestrictionsAcrossRestart(t *testing.T) {
	f := newPatchFixture(t)
	dir := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(dir)
	exportBudgetStep(t, f, "a")
	blocked := exportBudgetStep(t, f, "b")
	head, err := f.runs.AssistPatchHead(t.Context(), blocked.RunID)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := f.e.config.PatchStore.Load(t.Context(), blocked.RunID, head.AfterDigest)
	if err != nil || rec.ExportParts[blocked.Step].Reason == "" || len(rec.ExportParts[blocked.Step].Files) != 0 || !strings.Contains(string(rec.Files["budget/000"].Data), "blocked secret") {
		t.Fatal("fixture did not evict only optional snapshot bodies", err)
	}
	cfg := f.e.config
	cfg.PatchStore = assistpatch.NewCheckpoints(dir)
	f.e = newTestExecutor(t, cfg)
	current, err := f.runs.Run(t.Context(), blocked.RunID)
	if err != nil {
		t.Fatal(err)
	}
	current.Admission.Plan.Entries = append(current.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: "c", Template: "leaf"})
	f.runs.SeedRun(current)
	archive, manifest := f.deliver(t, "c")
	h, root := f.hold(t, "c", archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "budget/000"), []byte("blocked secret\nrefined\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("export uncertainty refused repair", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	cfg = f.e.config
	cfg.Pods, cfg.Cache = nil, nil
	cfg.PatchStore = assistpatch.NewCheckpoints(dir)
	f.e = newTestExecutor(t, cfg)
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Step: h.Step})
	if err == nil || got.Patch != "" {
		t.Fatal("eviction laundered a blocked predecessor into a later export", err)
	}
}

func exportBudgetStep(t *testing.T, f *patchFixture, step string) model.LiveHold {
	t.Helper()
	archive, manifest := f.base, []byte(nil)
	if step != "a" {
		archive, manifest = f.deliver(t, step)
	}
	h, root := f.hold(t, step, archive, manifest)
	content := "first fix\n"
	if step == "b" {
		content = "blocked secret\n"
		r, err := f.runs.Run(t.Context(), h.RunID)
		if err != nil {
			t.Fatal(err)
		}
		r.Admission.Plan.Entries[len(r.Admission.Plan.Entries)-1].SecretRoute = true
		f.runs.SeedRun(r)
	}
	if err := os.MkdirAll(filepath.Join(root, "budget"), 0755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < assistpatch.MaxFiles/2+1; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("budget/%03d", i)), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestPatchExportUnknownContributionCannotBeReclassified(t *testing.T) {
	prior := assistpatch.ExportPart{Reason: "patch export exceeds part bounds"}
	capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{"new-path": {File: assistpatch.File{Data: []byte("repair\n")}}}}
	next := assistpatch.Empty()
	next.Overlay["new-path"] = capture.Changes["new-path"].File
	if got := patchContribution(assistpatch.Empty(), next, capture, prior); got.Reason != prior.Reason {
		t.Error("unknown same-step provenance became exportable", got.Reason)
	}
	if !opaquePatchPreimage(assistpatch.Empty(), map[string]assistpatch.ExportPart{"earlier": prior}, "later", capture) {
		t.Error("unknown predecessor stopped restricting later edits")
	}
}
