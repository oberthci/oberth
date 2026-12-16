package argojob

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchSecretCheckBelongsToSeal(t *testing.T) {
	for _, mode := range []string{"clean", "secret", "unavailable"} {
		t.Run(mode, func(t *testing.T) { checkSecretSeal(t, mode) })
	}
}

func checkSecretSeal(t *testing.T, mode string) {
	t.Helper()
	f := newPatchFixture(t)
	dir := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(dir)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("safe repair\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		if mode == "unavailable" {
			return nil, context.Canceled
		}
		if mode == "secret" {
			return [][]byte{[]byte("safe repair")}, nil
		}
		return [][]byte{[]byte("invented credential")}, nil
	}
	err := f.fold(t, h)
	if err != nil {
		t.Fatal("export check refused repair", err)
	}

	r, _ := f.runs.Run(t.Context(), h.RunID)
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	config := f.e.config
	config.PatchStore = assistpatch.NewCheckpoints(dir)
	config.Pods, config.Cache = nil, nil
	config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		t.Error("retained read resolved expired credentials")
		return nil, context.Canceled
	}
	f.e = newTestExecutor(t, config)
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	checkSecretSealExport(t, mode, secretSealExport{page: got, err: err, digest: r.Assistance.Patch.Digest})
}

type secretSealExport struct {
	page   assistpatch.PageResult
	err    error
	digest string
}

func checkSecretSealExport(t *testing.T, mode string, result secretSealExport) {
	t.Helper()
	got, err, digest := result.page, result.err, result.digest
	if mode != "clean" {
		want := assistpatch.SecretReason
		if mode == "unavailable" {
			want = "patch secret check unavailable"
		}
		if err == nil || publicerr.Classify(err).Detail != `Step "a": `+want+"." || got.Patch != "" {
			t.Fatal("unchecked export accepted", err)
		}
	} else if err != nil || got.Metadata.Digest != digest || got.Patch == "" {
		t.Fatal("checked patch lost", got, err)
	}
}
