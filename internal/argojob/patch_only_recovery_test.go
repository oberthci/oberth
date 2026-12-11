package argojob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

const recoveryPatch = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-C a\n+fixed\n"

func TestPatchOnlyRejectedSubmissionLeavesPlainRerun(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	if err := os.WriteFile(filepath.Join(o.sourceRoot(), "a"), []byte("authored output\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: assistpatch.File{Data: []byte("C a\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed\n")}}}}
	if err := o.applySubmission(t.Context(), &c); err == nil {
		t.Fatal("preimage refusal missing")
	}
	for _, op := range []string{"preview", "capture"} {
		value, err := o.patchValue(t.Context(), op)
		if err != nil || len(value.(assistpatch.Capture).Changes) != 0 {
			t.Errorf("refused submission became pending patch: %s %v", op, err)
		}
	}
	if f := o.checkRerun(t.Context()); f != nil {
		t.Error("plain rerun after refused patch was blocked", f)
	}
	got, err := os.ReadFile(filepath.Join(o.sourceRoot(), "a"))
	if err != nil || string(got) != "authored output\n" {
		t.Fatal("rejection changed source", err)
	}
}

func TestPatchOnlyRejectedSubmissionPublicResume(t *testing.T) {
	f := newPatchFixture(t)
	f.binding.RepositoryID, f.binding.Ref, f.binding.Trigger = 1, "refs/heads/work", "branch"
	f.binding.Identity = sourcecontract.Digest([]byte("pipeline admission"))
	f.binding.SpecSHA256 = sourcecontract.Digest([]byte("pipeline spec"))
	initial, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	_, initial.Admission.Plan, _ = upstreamGraph()
	f.runs.SeedRun(initial)
	h, root := f.hold(t, "test", f.base, nil)
	q, _ := preparePipelineResume(t, f, h)
	q.FromStep = ""
	o := f.pods.owners[h.PodName]
	o.config.patchOnly = true
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Admission.Plan.Entries {
		if r.Admission.Plan.Entries[i].Path == h.Step {
			r.Admission.Plan.Entries[i].HoldPatchOnly = "shared storage"
		}
	}
	f.runs.SeedRun(r)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("authored output\n"), 0600); err != nil {
		t.Fatal(err)
	}
	q.Patch = recoveryPatch
	if err := f.e.HoldResume(t.Context(), q); err == nil {
		t.Fatal("preimage refusal missing")
	}
	q.Patch = ""
	if err := f.e.HoldResume(t.Context(), q); err != nil {
		t.Fatal("plain resume could not prepare or dispatch", err)
	}
	if len(o.dispatch) != 1 {
		t.Fatal("plain rerun after refusal did not dispatch")
	}
	current, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || len(current.Assistance.Patch.Files) != 0 || current.Assistance.Patch.Size != 0 {
		t.Fatal("rejected patch exported", err)
	}
}
