package argojob

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBinaryExportSecretSealAndRestart(t *testing.T) {
	for _, mode := range []string{"original", "replacement", "clean", "unavailable"} {
		t.Run(mode, func(t *testing.T) { checkBinarySecretSeal(t, mode) })
	}
}

func checkBinarySecretSeal(t *testing.T, mode string) {
	t.Helper()
	f := newPatchFixture(t)
	before, after := "\x00old binary", "\x00safe binary"
	if mode == "original" {
		before += "invented credential"
	}
	if mode == "replacement" {
		after += "invented credential"
	}
	f.base = patchArchive(t, map[string]string{"a": before, "b": "C b\n"})
	directory := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		if mode == "unavailable" {
			return nil, context.Canceled
		}
		return [][]byte{[]byte("invented credential")}, nil
	}
	a, root := f.hold(t, "a", f.base, nil)
	b, other := f.hold(t, "b", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte(after), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal("export check refused repair", err)
	}
	if err := os.WriteFile(filepath.Join(other, "b"), []byte("\x00public repair"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, b); err != nil {
		t.Fatal("unrelated repair refused", err)
	}
	r, _ := f.runs.Run(t.Context(), a.RunID)
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	checkBinarySecretReads(t, f, mode)
	cfg := f.e.config
	cfg.PatchStore = assistpatch.NewCheckpoints(directory)
	cfg.Pods, cfg.Cache = nil, nil
	cfg.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		t.Error("retained read resolved expired credentials")
		return nil, context.Canceled
	}
	f.e = newTestExecutor(t, cfg)
	checkBinarySecretReads(t, f, mode)
}

func checkBinarySecretReads(t *testing.T, f *patchFixture, mode string) {
	t.Helper()
	for _, step := range []string{"", "a", "b"} {
		checkBinarySecretPage(t, f, mode, step)
	}
}

func checkBinarySecretPage(t *testing.T, f *patchFixture, mode, step string) {
	t.Helper()
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Step: step})
	blocked := mode != "clean" && (step != "b" || mode == "unavailable")
	if !blocked {
		if err != nil || !strings.Contains(got.Patch, "GIT binary patch\n") {
			t.Fatal("safe binary export refused", mode, step, err)
		}
		return
	}
	reason := assistpatch.SecretReason
	if mode == "unavailable" {
		reason = "patch secret check unavailable"
	}
	if err == nil || !strings.Contains(publicerr.Classify(err).Detail, reason) || got.Patch != "" || len(got.Metadata.Files) != 0 {
		t.Fatal("unchecked binary export accepted", mode, step, err)
	}
}
