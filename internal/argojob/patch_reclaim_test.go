package argojob

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchReclaimedCheckpointCannotReadCachedOrPodSource(t *testing.T) {
	f, dir, _, _ := endedCheckpoint(t, stepmodel.RunPassed)
	f.e.config.Workflows = checkpointStartupNative("absent")
	assertEndedPatchReadable(t, f)
	if err := f.e.config.PatchStore.Drop(f.binding.RunID); err != nil {
		t.Fatal(err)
	}
	for _, restart := range []bool{false, true} {
		if restart {
			cfg := f.e.config
			cfg.PatchStore = assistpatch.NewCheckpoints(dir)
			f.e = newTestExecutor(t, cfg)
		}
		got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
		if err == nil || got.Patch != "" || publicerr.Classify(err).Reason() != "Saved patch is unavailable." {
			t.Fatal("cached source disclosed reclaimed patch", restart, err)
		}
	}
}

func TestPatchExportAdviceOnlyOffersReadableParts(t *testing.T) {
	for _, other := range []bool{false, true} {
		parts := map[string]assistpatch.ExportPart{"checks": {Reason: "patch export storage reclaimed"}}
		want := "Push your reviewed patch for a fresh run."
		if other {
			parts["other"] = assistpatch.ExportPart{Files: map[string]assistpatch.File{"a": {Data: []byte("safe\n")}}, CheckedDigest: "checked"}
			want = "Read other parts with oberth run patch <run> --step <step>."
		}
		s := assistpatch.Empty()
		s.ExportParts = parts
		for _, step := range []string{"", "checks"} {
			_, err := newPatchFixture(t).e.exportPatchPart(t.Context(), stateport.Run{}, s, step)
			if err == nil || publicerr.Classify(err).Remedy() != want {
				t.Fatal("wrong export remedy", step, err)
			}
		}
	}
}

// A real checkpoint producer must reclaim ended content before sealing a live
// repair, including when both the store and executor have been recreated.
func TestPatchResumeReclaimsEndedCheckpoint(t *testing.T) {
	f := newPatchFixture(t)
	dir := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(dir)
	ended, err := f.runs.Run(t.Context(), f.binding.RunID)
	patchTestOK(t, err)
	ended.ID, ended.Status, ended.FinishedAt = "ended-repair", stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(ended)
	s, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{"saved": {File: assistpatch.File{Data: []byte("saved\n")}}}}, nil, nil)
	patchTestOK(t, err)
	rec := assistpatch.Recovery{Manifest: s.Manifest(ended.ID, "commit", "native", "pod"), Files: s.Overlay}
	if err := f.e.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), rec); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 256; i++ {
		file, err := os.CreateTemp(dir, "occupied-")
		patchTestOK(t, err)
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cfg := f.e.config
	cfg.PatchStore = assistpatch.NewCheckpoints(dir)
	f.e = newTestExecutor(t, cfg)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fresh repair\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("ended saved patch refused live repair", err)
	}
	if exists, err := f.e.config.PatchStore.Exists(ended.ID); err != nil || exists {
		t.Fatal("ended checkpoint still consumes capacity", exists, err)
	}
	archive, _ := f.deliver(t, "next")
	data, err := os.ReadFile(filepath.Join(unpackPatchArchive(t, archive), "a"))
	if err != nil || !strings.Contains(string(data), "fresh repair") {
		t.Fatal("source repair lost", err)
	}
}

func patchTestOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
