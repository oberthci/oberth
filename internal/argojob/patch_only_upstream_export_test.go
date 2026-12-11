package argojob

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestPatchOnlyUpstreamResetExportsOnlySubmittedSource(t *testing.T) {
	f := newPatchFixture(t)
	f.binding.RepositoryID, f.binding.Ref, f.binding.Trigger = 1, "refs/heads/work", "branch"
	f.binding.Identity = sourcecontract.Digest([]byte("pipeline admission"))
	f.binding.SpecSHA256 = sourcecontract.Digest([]byte("pipeline spec"))
	f.base = patchArchive(t, map[string]string{"a": "broken\n"})
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	_, r.Admission.Plan, _ = upstreamGraph()
	f.runs.SeedRun(r)
	h, root := f.hold(t, "test", f.base, nil)
	q, native := preparePipelineResume(t, f, h)
	r, err = f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Admission.Plan.Entries {
		if r.Admission.Plan.Entries[i].Path == h.Step {
			r.Admission.Plan.Entries[i].HoldPatchOnly = "shared storage"
		}
	}
	f.runs.SeedRun(r)
	o := f.pods.owners[h.PodName]
	o.mu.Lock()
	o.config.patchOnly = true
	o.unlock()
	if err := os.WriteFile(filepath.Join(root, "unsubmitted-private.txt"), []byte("runtime-private-canary"), 0600); err != nil {
		t.Fatal(err)
	}
	q.Patch = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-broken\n+fixed\n"
	if err := f.e.HoldResume(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if _, kept := native.w.Status.Nodes[h.NodeID]; kept {
		t.Fatal("upstream reset retained the held attempt")
	}
	checkSubmittedUpstreamExport(t, f, h.RunID)
}

func checkSubmittedUpstreamExport(t *testing.T, f *patchFixture, id string) {
	t.Helper()
	f.e.patches = assistpatch.NewMemory()
	archive, _ := f.deliver(t, "gen-fresh")
	fresh := unpackPatchArchive(t, archive)
	got, err := os.ReadFile(filepath.Join(fresh, "a"))
	if err != nil || string(got) != "fixed\n" {
		t.Fatal("fresh source lost submitted fix", err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "unsubmitted-private.txt")); !os.IsNotExist(err) {
		t.Fatal("runtime file entered upstream export", err)
	}
	current, err := f.runs.Run(t.Context(), id)
	if err != nil || !reflect.DeepEqual(current.Assistance.Patch.Files, []string{"a"}) {
		t.Fatal("upstream checkpoint lost submitted-only boundary", err)
	}
}
