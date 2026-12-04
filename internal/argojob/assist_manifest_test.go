package argojob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAssistMissingManifestCannotBecomePodPolicyOnLaterHold(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	manifest := filepath.Join(o.runtime.root, assistpatch.ManifestFile)
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	o.mu.Lock()
	o.delivered = nil
	o.captureEntry(t.Context())
	o.mu.Unlock()
	writeForgedAssistManifest(t, o)
	if err := f.fold(t, h); err != nil {
		t.Fatal("unchanged first hold could not resume", err)
	}
	advanceUnchangedAssistHold(t, o, h)
	if o.manifestErr == nil || o.delivered != nil {
		t.Fatal("later hold replaced the missing delivery with Pod-writable policy")
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("unreviewed edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	h.Generation = 2
	var capture assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "capture", &capture); err == nil || publicerr.Classify(err).Reason() != assistpatch.CaptureReason {
		t.Fatal("second hold captured an unreviewed edit as zero changes", capture, err)
	}
	if o.captured || len(o.dispatch) != 0 {
		t.Fatal("refused edit could dispatch")
	}
}

func TestAssistManifestRequiresServerDeliveryRecord(t *testing.T) {
	for _, missingRecord := range []bool{false, true} {
		t.Run(map[bool]string{false: "forged policy", true: "no delivery record"}[missingRecord], func(t *testing.T) {
			f := newPatchFixture(t)
			h, root := f.hold(t, "a", f.base, nil)
			o := f.pods.owners["a"]
			writeForgedAssistManifest(t, o)
			o.mu.Lock()
			o.delivered = nil // Model a forged file present at the first hold entry.
			o.captureEntry(t.Context())
			o.mu.Unlock()
			if missingRecord {
				f.e.config.Infrastructure = nil
			}
			if err := os.WriteFile(filepath.Join(root, "a"), []byte("unreviewed edit\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := f.fold(t, h); err == nil || publicerr.Classify(err).Reason() != assistpatch.CaptureReason {
				t.Fatal("Pod-authored ignore policy enabled zero-change resume", err)
			}
			if err := os.WriteFile(filepath.Join(root, "a"), []byte("C a\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := f.fold(t, h); err != nil {
				t.Fatal("untrusted policy prevented an unchanged resume", err)
			}
		})
	}
}

func writeForgedAssistManifest(t *testing.T, o *holdOwner) {
	t.Helper()
	m := o.manifest
	m.Ignores = map[string][]byte{".gitignore": []byte("*\n")}
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.runtime.root, assistpatch.ManifestFile), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func advanceUnchangedAssistHold(t *testing.T, o *holdOwner, h model.LiveHold) {
	t.Helper()
	request := holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"}
	_, frame, _, _ := o.admit(t.Context(), request)
	if frame.Type != "rerunning" {
		t.Fatal("first resume did not dispatch", frame)
	}
	<-o.dispatch
	if o.finishAuthored(t.Context(), holdCommandResult{request: request, code: 7}) || o.generation != 2 {
		t.Fatal("failed rerun did not reenter hold")
	}
}
