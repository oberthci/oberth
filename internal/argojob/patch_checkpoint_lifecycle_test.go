package argojob

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAssistCheckpointCleanSecretRunCanSeal(t *testing.T) {
	f := newPatchFixture(t)
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	h, root := f.hold(t, "a", f.base, nil)
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Grants = []admissioncontract.GrantEvidence{{Kind: "secret", Path: "test/key"}}
	f.runs.SeedRun(r)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("safe fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatalf("clean fix on secret-enabled run cannot seal: %v", err)
	}
	f.e = New(f.e.config)
	archive, _ := f.deliver(t, "next")
	got, err := os.ReadFile(filepath.Join(unpackPatchArchive(t, archive), "a"))
	if err != nil || string(got) != "safe fix\n" {
		t.Fatal("secret-enabled resume lost its checkpoint", string(got), err)
	}
	r, err = f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunPassed
	f.runs.SeedRun(r)
	checkCheckpointExportRefusal(t, f, "patch secret check unavailable")
	f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		return [][]byte{[]byte("safe fix")}, nil
	}
	checkCheckpointExportRefusal(t, f, assistpatch.SecretReason)
}

func checkCheckpointExportRefusal(t *testing.T, f *patchFixture, reason string) {
	t.Helper()
	page, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Limit: 1})
	if err == nil || !strings.Contains(err.Error(), reason) || page.Patch != "" || len(page.Metadata.Files) != 0 {
		t.Fatal("checkpoint export bypassed secret check", page, err)
	}
}

func checkpointCollection(t *testing.T, mode string) (deadlineTrial, *tracking, string) {
	t.Helper()
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	tr.plan.Entries[0].HoldArmed = true
	dir := filepath.Join(t.TempDir(), "patches")
	f.executor.config.PatchStore = assistpatch.NewCheckpoints(dir)
	s, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{"file": {File: assistpatch.File{Data: []byte("private fix\n")}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := tr.binding
	rec := assistpatch.Recovery{Manifest: s.Manifest(b.RunID, b.Revision.Commit, b.Workflow.UID, "producer"), Files: s.Overlay}
	if err := f.executor.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), rec); err != nil {
		t.Fatal(err)
	}
	if mode == "absent" {
		if err := f.client.Delete(t.Context(), f.name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
	} else {
		tr.historical = mode == "historical"
		f.clock.SetTime(tr.collectionUntil)
	}
	return f, tr, dir
}

func settleCheckpointCollection(t *testing.T, f deadlineTrial, tr *tracking) error {
	t.Helper()
	if f.executor.collectionExpired(tr) {
		f.executor.process(t.Context(), f.name)
		return nil
	}
	return f.executor.observeArchiveSource(t.Context(), tr, true)
}

func TestAssistCheckpointCleanupAllExits(t *testing.T) {
	for _, mode := range []string{"deadline", "absent", "historical"} {
		t.Run(mode, func(t *testing.T) {
			f, tr, dir := checkpointCollection(t, mode)
			if err := settleCheckpointCollection(t, f, tr); err != nil || !tr.settled {
				t.Fatal("collection did not settle", err)
			}
			if mode == "deadline" {
				assertCollectionGivenUp(t, f, "store-begin-refusal")
				deleteReleasedCollection(t, f)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatal("collection retained private checkpoints", entries, err)
			}
		})
	}
}

func TestAssistCheckpointCleanupRetriesBeforeRetirement(t *testing.T) {
	for _, mode := range []string{"deadline", "absent", "historical"} {
		t.Run(mode, func(t *testing.T) { checkCheckpointCleanupRetry(t, mode) })
	}
}

func checkCheckpointCleanupRetry(t *testing.T, mode string) {
	t.Helper()
	f, tr, dir := checkpointCollection(t, mode)
	// An unsafe directory makes deletion refuse even when tests run as root.
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	checkCheckpointDeletionPending(t, f, tr)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if mode != "absent" {
		if !tr.archiveRetryAt.After(f.clock.Now()) {
			t.Fatal("failed deletion did not schedule a retry")
		}
		f.clock.SetTime(tr.archiveRetryAt)
	}
	if err := settleCheckpointCollection(t, f, tr); err != nil || !tr.settled {
		t.Fatal("collection did not retry deletion", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("retry retained private checkpoints", entries, err)
	}
}

func checkCheckpointDeletionPending(t *testing.T, f deadlineTrial, tr *tracking) {
	t.Helper()
	err := settleCheckpointCollection(t, f, tr)
	if tr.settled || f.executor.tracked[f.name] != tr || !f.executor.collectionExpired(tr) && err == nil {
		t.Fatal("failed deletion retired collection", err)
	}
	if !tr.historical && f.executor.collectionExpired(tr) {
		w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
		if err != nil || !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
			t.Fatal("failed deletion released recovery fence", w, err)
		}
	}
}
