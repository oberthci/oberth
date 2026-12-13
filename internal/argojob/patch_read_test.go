package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAssistPatchReadDoesNotResume(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("reviewed fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	before, _ := f.runs.Run(t.Context(), h.RunID)
	audits := f.runs.Audits()
	owner := f.pods.owners["a"]
	owner.mu.Lock()
	deadline := owner.deadline
	snapshot := owner.snapshot
	owner.mu.Unlock()
	var c assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "preview", &c); err != nil {
		t.Fatal(err)
	}
	if string(c.Changes["a"].File.Data) != "reviewed fix\n" {
		t.Fatal("preview lost edits", c)
	}
	owner.mu.Lock()
	unchanged := owner.pickedUp && !owner.deadline.Before(deadline) && reflect.DeepEqual(owner.snapshot, snapshot)
	owner.mu.Unlock()
	assertPreviewOpen(t, owner)
	if !unchanged {
		t.Fatal("preview lost pickup or changed snapshot")
	}
	after, _ := f.runs.Run(t.Context(), h.RunID)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(audits, f.runs.Audits()) {
		t.Fatal("read mutated durable state")
	}
	// Preview must leave arbitrary inspection available.
	out, err := f.e.relayHold(t.Context(), h, ExecRequest{Command: append(holdOperation(h, "exec", "after-read"), "--", "true")}, 1024)
	if err != nil || out.ExitCode != 0 {
		t.Fatal("preview froze inspection", out, err)
	}
}
func TestAssistPatchMemoryLifetime(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("final fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	copy := lastHeldPatchCopy(t, f, h)
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	r, _ := f.runs.Run(t.Context(), h.RunID)
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err != nil || got.Patch != string(copy) || got.Metadata.Digest != r.Assistance.Patch.Digest {
		t.Fatal("terminal memory lost last patch", got, err)
	}
	checkTerminalPatchBinding(t, f)
	checkStalePatchMetadata(t, f, r)
	for _, mode := range []string{"collection", "restart"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "collection" {
				f.e.patches.Drop(r.ID)
			} else {
				f.e.patches = assistpatch.NewMemory()
			}
			got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
			if err == nil || got.Patch != "" || len(got.Metadata.Files) > 0 {
				t.Fatal("missing bytes became a patch", got, err)
			}
		})
	}
}
func TestAssistPatchRunSecretResolution(t *testing.T) {
	f := newPatchFixture(t)
	r, _ := f.runs.Run(t.Context(), "patch-run")
	r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{SecretRoute: true})
	if _, err := f.e.patchSecrets(t.Context(), r); err == nil {
		t.Fatal("unresolved run secret allowed export")
	}
	f.e.config.PatchSecrets = func(_ context.Context, got stateport.Run) ([][]byte, error) {
		if got.ID != r.ID {
			t.Fatal("another run resolved")
		}
		return [][]byte{[]byte("exact value")}, nil
	}
	values, err := f.e.patchSecrets(t.Context(), r)
	if err != nil || string(values[0]) != "exact value" {
		t.Fatal(values, err)
	}
}
func TestAssistPatchSecretResolutionFailureHasNoDetail(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	r, _ := f.runs.Run(t.Context(), h.RunID)
	r.Admission.Plan.Entries[0].SecretRoute = true
	f.runs.SeedRun(r)
	err := f.fold(t, h)
	if err != nil {
		t.Fatal("export uncertainty refused repair", err)
	}
	r, _ = f.runs.Run(t.Context(), h.RunID)
	if r.Assistance.Patch.State != "sealed" {
		t.Fatal("repair was not sealed")
	}
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err == nil || got.Patch != "" || publicerr.Classify(err).Detail != `Step "a": `+secretCaptureReason+"." {
		t.Fatal("unchecked export accepted", err)
	}
}

func assertPreviewOpen(t *testing.T, owner *holdOwner) {
	t.Helper()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.closed || owner.closing || owner.captured || owner.rerun != nil {
		t.Fatal("preview closed or froze hold")
	}
}

func checkTerminalPatchBinding(t *testing.T, f *patchFixture) {
	t.Helper()
	for _, mode := range []string{"native", "namespace", "source"} {
		b := f.binding
		switch mode {
		case "native":
			b.Workflow.UID = "another"
		case "namespace":
			b.Workflow.Namespace = "other"
		case "source":
			b.Revision.Commit = strings.Repeat("d", 40)
		}
		got, err := f.e.RunPatch(t.Context(), b, assistpatch.ReadRequest{})
		if err == nil || got.Patch != "" {
			t.Fatal("terminal binding bypassed", mode, got, err)
		}
	}
}
func TestAssistPatchGrantResolutionUnavailable(t *testing.T) {
	f := newPatchFixture(t)
	r, _ := f.runs.Run(t.Context(), "patch-run")
	r.Admission.Grants = []admissioncontract.GrantEvidence{{Kind: "secret", Path: "private/key"}}
	if _, err := f.e.patchSecrets(t.Context(), r); err == nil {
		t.Fatal("unresolved declared grant exported")
	}
}
func TestAssistPatchFailureChannels(t *testing.T) {
	canary := "synthetic-private-diagnostic"
	err := patchRPCFailure(holdFrame{Type: "refused", Reason: canary}, true)
	if strings.Contains(err.Error(), canary) || publicerr.Classify(err).Detail != "" {
		t.Fatal("native diagnostic disclosed", err)
	}
}

func checkStalePatchMetadata(t *testing.T, f *patchFixture, r stateport.Run) {
	t.Helper()
	for _, mode := range []string{"digest", "version"} {
		stale := r
		if mode == "digest" {
			stale.Assistance.Patch.Digest = strings.Repeat("d", 64)
		} else {
			stale.Assistance.Patch.Version++
		}
		f.runs.SeedRun(stale)
		denied, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
		if err == nil || denied.Patch != "" {
			t.Fatal("stale memory served", mode, denied, err)
		}
	}
	f.runs.SeedRun(r)
}

func lastHeldPatchCopy(t *testing.T, f *patchFixture, h model.LiveHold) []byte {
	t.Helper()
	var c assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "preview", &c); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := f.e.composeHeldPatch(t.Context(), r, assistpatch.Empty(), heldCapture{sequence: 1, capture: c})
	if err != nil {
		t.Fatal(err)
	}
	return candidate.Patch
}

func TestAssistPatchPreviewPreservesTrackedIgnoredFiles(t *testing.T) {
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "C a\n", "b": "C b\n", ".gitignore": "build/\n", "build/tracked": "tracked C\n"})
	archive, manifest := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "build/tracked"), []byte("tracked fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build/ignored"), []byte{0}, 0644); err != nil {
		t.Fatal(err)
	}
	preview := lastHeldPatchCopy(t, f, h)
	if !strings.Contains(string(preview), "+tracked fix\n") || strings.Contains(string(preview), "build/ignored") {
		t.Fatal("preview lost tracked edit or exported ignored output", string(preview))
	}
	assertPreviewOpen(t, f.pods.owners["a"])
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	if err := f.e.patches.With(t.Context(), h.RunID, func(s *assistpatch.State, present bool) error {
		if !present || string(s.Patch) != string(preview) {
			t.Fatal("preview differs from released patch", string(s.Patch))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
