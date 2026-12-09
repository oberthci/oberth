package argojob

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAssistMissingManifestRefusesEditsWithoutBlockingChain(t *testing.T) {
	for _, edited := range []bool{false, true} {
		t.Run(map[bool]string{false: "no edits", true: "reverted edits"}[edited], func(t *testing.T) {
			checkMissingAssistManifest(t, edited)
		})
	}
}

func TestAssistQuotaRefusalCanRetryResume(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("retryable fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	release, entered := make(chan struct{}), make(chan struct{}, 7)
	done := make(chan error, 7)
	for i := range 7 {
		id := "busy-" + strconv.Itoa(i)
		go func() {
			done <- f.e.patches.With(t.Context(), id, func(*assistpatch.State, bool) error {
				entered <- struct{}{}
				<-release
				return context.Canceled // Release the whole reservation.
			})
		}()
		<-entered
	}
	err := f.fold(t, h)
	close(release)
	for range 7 {
		<-done
	}
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != assistpatch.CapacityReason || p.Remedy() != assistpatch.CapacityRemedy {
		t.Fatal("quota lacks shared-capacity retry guidance", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || r.Assistance.Patch.State == "blocked" || r.Assistance.Cycles[0].Cause == "patch_blocked" {
		t.Fatal("temporary quota refusal poisoned the patch chain", r.Assistance, err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("resume remained blocked after capacity was released", err)
	}
}

func checkMissingAssistManifest(t *testing.T, edited bool) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	if err := os.Remove(filepath.Join(o.runtime.root, assistpatch.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	o.mu.Lock()
	o.delivered = nil
	o.captureEntry(t.Context())
	o.mu.Unlock()
	if o.manifestErr == nil || o.captureErr != nil || o.snapshot == nil {
		t.Fatal("missing manifest lost the unchanged-workspace baseline")
	}
	f.e.config.AssistSource = nil // Policy preparation remains unavailable.
	if edited {
		checkMissingManifestEditRefusal(t, f, h, root)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("unchanged workspace could not resume without policy", err)
	}
	checkUnchangedAssistSource(t, f, h)
	child, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
	if child != nil || frame.Type != "rerunning" {
		t.Fatal("zero-edit resume did not dispatch", frame)
	}
}

func checkMissingManifestEditRefusal(t *testing.T, f *patchFixture, h model.LiveHold, root string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	err := f.fold(t, h)
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != assistpatch.CaptureReason || p.Remedy() != assistpatch.CaptureRemedy {
		t.Fatal("capture lacks a precise manifest refusal", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || r.Assistance.Patch.State == "blocked" || r.Assistance.Cycles[0].Cause == "patch_blocked" {
		t.Fatal("missing manifest poisoned the patch chain", r.Assistance, err)
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("C a\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

func checkUnchangedAssistSource(t *testing.T, f *patchFixture, h model.LiveHold) {
	t.Helper()
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || r.Assistance.Patch.Version != 0 || r.Assistance.Patch.State == "blocked" {
		t.Fatal("zero-edit resume created a patch chain", r.Assistance, err)
	}
	body, _ := f.deliver(t, "later")
	if !bytes.Equal(body, f.base) {
		t.Fatal("zero-edit resume prevented later sealed source delivery")
	}
}
