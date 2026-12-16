package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type releasedPatchFixture struct {
	f      *patchFixture
	hold   model.LiveHold
	record assistpatch.Recovery
	patch  []byte
}

// The fixtures were written by the exact 86a8f225 whole-file emitter, using
// checkpointFixture and its real Fold/checkpoint path. The manifest is unversioned.
func releasedPatchRecord(t *testing.T) (assistpatch.Recovery, []byte) {
	t.Helper()
	body, err := os.ReadFile("testdata/released-patch-checkpoint.json")
	if err != nil {
		t.Fatal(err)
	}
	var records []assistpatch.Recovery
	if err := json.Unmarshal(body, &records); err != nil || len(records) != 1 || bytes.Contains(body, []byte("PatchFormat")) {
		t.Fatal("fixture is not a released unversioned checkpoint", err)
	}
	patch, err := os.ReadFile("testdata/released-patch.diff")
	if err != nil || sourcecontract.Digest(patch) != records[0].Manifest.Patch || !records[0].Valid() {
		t.Fatal("released fixture identity changed", err)
	}
	return records[0], patch
}

func releasedCheckpoint(t *testing.T) releasedPatchFixture {
	t.Helper()
	record, patch := releasedPatchRecord(t)
	f := newPatchFixture(t)
	directory := filepath.Join(t.TempDir(), "patches")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	bootstrap := assistpatch.Manifest{Run: record.Manifest.Run, Commit: record.Manifest.Commit, NativeUID: record.Manifest.NativeUID, PodUID: record.Manifest.PodUID, Chain: assistpatch.EmptyChain(), Files: map[string]assistpatch.Stamp{}}
	manifest, err := bootstrap.Encode()
	if err != nil {
		t.Fatal(err)
	}
	h, root := f.hold(t, "a", f.base, manifest)
	if err := os.WriteFile(filepath.Join(root, "a"), record.Files["a"].Data, 0644); err != nil {
		t.Fatal(err)
	}
	var capture assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "capture", &capture); err != nil {
		t.Fatal(err)
	}
	// Install the original disk bytes, without rewriting through the new schema.
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	wire, err := os.ReadFile("testdata/released-patch-checkpoint.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, assistpatch.CheckpointName(record.Manifest.Run)), wire, 0600); err != nil {
		t.Fatal(err)
	}
	q := HoldResumeRequest{Binding: f.binding, Hold: h}
	cycle, err := f.runs.AssistCycle(t.Context(), patchCycleQuery(q))
	if err != nil {
		t.Fatal(err)
	}
	metadata := model.AssistPatch{State: "sealed", Digest: record.Manifest.Patch, Size: int64(len(patch)), Files: assistpatch.Paths(record.Files)}
	if err := f.e.savePatch(t.Context(), q, cycle, patchCheckpoint{patch: metadata, before: assistpatch.EmptyChain(), after: record.Manifest.Chain}); err != nil {
		t.Fatal(err)
	}
	f.e = newTestExecutor(t, f.e.config)
	return releasedPatchFixture{f: f, hold: h, record: record, patch: patch}
}

func TestReleasedCheckpointTerminalRestart(t *testing.T) {
	p := releasedCheckpoint(t)
	r, err := p.f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(p.f.e.config.Now())
	p.f.runs.SeedRun(r)
	page, err := p.f.e.RunPatch(t.Context(), p.f.binding, assistpatch.ReadRequest{})
	if err != nil || page.Patch != string(p.patch) || page.Metadata.Digest != r.Assistance.Patch.Digest || page.Metadata.Size != int64(len(p.patch)) {
		t.Fatal("released checkpoint did not retain its exact sealed patch", page.Metadata, err)
	}
	p.f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		return [][]byte{[]byte("durable fix")}, nil
	}
	page, err = p.f.e.RunPatch(t.Context(), p.f.binding, assistpatch.ReadRequest{Limit: 1})
	if err == nil || page.Patch != "" || len(page.Metadata.Files) != 0 {
		t.Fatal("released bytes bypassed current whole-patch secret checking", page.Metadata, err)
	}
}

func TestReleasedCheckpointSourceDelivery(t *testing.T) {
	p := releasedCheckpoint(t)
	archive, manifest := p.f.deliver(t, "next")
	root := unpackPatchArchive(t, archive)
	got, err := os.ReadFile(filepath.Join(root, "a"))
	if err != nil || !bytes.Equal(got, p.record.Files["a"].Data) {
		t.Fatal("released checkpoint lost its source overlay", err)
	}
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || m.Patch != p.record.Manifest.Patch || m.Chain != p.record.Manifest.Chain {
		t.Fatal("source delivery changed the released identity", m, err)
	}
}

func TestReleasedCheckpointRecapture(t *testing.T) {
	p := releasedCheckpoint(t)
	if err := p.f.e.patchRPC(t.Context(), p.hold, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.f.fold(t, p.hold); err != nil {
		t.Fatal("released sealed capture could not be re-established", err)
	}
	r, err := p.f.runs.Run(t.Context(), "patch-run")
	if err != nil || r.Assistance.Patch.Digest != p.record.Manifest.Patch || r.Assistance.Patch.Size != int64(len(p.patch)) {
		t.Fatal("recapture changed the sealed identity", r.Assistance.Patch, err)
	}
}

func TestReleasedCheckpointRejectsReboundOverlay(t *testing.T) {
	p := releasedCheckpoint(t)
	p.record.Files["a"] = assistpatch.File{Data: []byte("unsealed replacement\n")}
	p.record.Manifest.Files["a"] = p.record.Files["a"].Stamp()
	if !p.record.Valid() {
		t.Fatal("fixture must pass its local file-stamp checks")
	}
	r, err := p.f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.f.e.rebuildPatch(t.Context(), r, p.record); err == nil {
		t.Fatal("locally re-stamped files bypassed the durable patch digest")
	}
}

func TestReleasedCheckpointNoopPreviewKeepsDigest(t *testing.T) {
	p := releasedCheckpoint(t)
	r, err := p.f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	before, err := p.f.e.rebuildPatch(t.Context(), r, p.record)
	if err != nil {
		t.Fatal(err)
	}
	after, err := p.f.e.composeHeldPatch(t.Context(), r, before, heldCapture{sequence: 1})
	if err != nil || !bytes.Equal(after.Patch, p.patch) || after.Metadata.Digest != before.Metadata.Digest || after.Metadata.Size != before.Metadata.Size {
		t.Fatal("no-op preview re-encoded a sealed patch", after.Metadata, err)
	}
}

func TestReleasedCheckpointRejectsFormatAndSizeChanges(t *testing.T) {
	for _, mode := range []string{"unknown format", "different format", "size"} {
		t.Run(mode, func(t *testing.T) {
			p := releasedCheckpoint(t)
			r, err := p.f.runs.Run(t.Context(), "patch-run")
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "unknown format":
				p.record.Manifest.PatchFormat = 99
			case "different format":
				p.record.Manifest.PatchFormat = assistpatch.PatchFormatUnified
			case "size":
				r.Assistance.Patch.Size++
			}
			if _, err := p.f.e.rebuildPatch(t.Context(), r, p.record); err == nil {
				t.Fatal("recorded format or size bypassed sealed identity checks")
			}
		})
	}
}

func TestReleasedCheckpointNextFixUsesUnifiedFormat(t *testing.T) {
	p := releasedCheckpoint(t)
	archive, manifest := p.f.deliver(t, "b")
	h, root := p.f.hold(t, "b", archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "b"), []byte("next fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := p.f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	p.f.e = newTestExecutor(t, p.f.e.config)
	archive, manifest = p.f.deliver(t, "next")
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || m.PatchFormat != assistpatch.PatchFormatUnified || m.Patch == p.record.Manifest.Patch {
		t.Fatal("new fix did not use the current encoding", m, err)
	}
	root = unpackPatchArchive(t, archive)
	for path, want := range map[string]string{"a": "durable fix\n", "b": "next fix\n"} {
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(got) != want {
			t.Fatal("new-format recovery lost an overlay", path, err)
		}
	}
	if err := p.f.e.patchRPC(t.Context(), h, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.f.fold(t, h); err != nil {
		t.Fatal("current-format recapture used the preceding checkpoint's encoding", err)
	}
}
