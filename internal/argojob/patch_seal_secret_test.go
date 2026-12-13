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
		t.Run(mode, func(t *testing.T) {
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
			if mode != "clean" {
				want := assistpatch.SecretReason
				if mode == "unavailable" {
					want = "patch secret check unavailable"
				}
				if err == nil || publicerr.Classify(err).Reason() != want {
					t.Fatalf("seal: %v, want %s", err, want)
				}
				r, _ := f.runs.Run(t.Context(), h.RunID)
				if r.Assistance.Patch.State == "sealed" {
					t.Fatal("unchecked patch sealed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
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
			f.e = New(config)
			got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
			if err != nil || got.Metadata.Digest != r.Assistance.Patch.Digest || got.Patch == "" {
				t.Fatal("checked patch lost", got, err)
			}
		})
	}
}
