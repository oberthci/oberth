package argojob

import (
	"bytes"
	"io"
	"math/rand"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestLiveCommitCachedLargeArchive(t *testing.T) {
	gittest.NativeProcess(t)
	repo := gittest.New(t)
	padding := make([]byte, 14<<20)
	_, _ = rand.New(rand.NewSource(1)).Read(padding)
	repo.Write(t, "payload.bin", padding)
	base := repo.CommitFile(t, "large unchanged source")
	repo.Write(t, "file.txt", []byte("passes\n"))
	fix := repo.CommitFile(t, "committed source fix")
	repo.Git(t, repo.Work, "push", repo.Bare, "HEAD:refs/heads/main")
	cache := repo.Cache(t, nil)
	for _, only := range []bool{false, true} {
		t.Run(map[bool]string{false: "exec", true: "patch-only"}[only], func(t *testing.T) {
			bindings := repo.Bindings(base, fix)
			// An admitted branch fix carries its ref snapshot; without refs/
			// the installed .git is no repository.
			bindings[1] = repo.Binding()
			bindings[1].Revision.Commit = fix
			bindings[1].Export.Ref.ObjectSHA, bindings[1].Export.Ref.CommitSHA = fix, fix
			original, err := cache.Stage(t.Context(), bindings[0])
			requirePatchStep(t, err)
			data, err := io.ReadAll(original.Body)
			requirePatchStep(t, err)
			requirePatchStep(t, original.Body.Close())
			root := unpackPatchArchive(t, data)
			r := liveCheckoutRuntime(t, root)
			r.command = []string{"sh", "-ec", `test "$(git rev-parse HEAD)" = ` + fix + `; test "$(git show :file.txt)" = passes`}
			env := r.env
			r.env = func(k string) string {
				if k == "OBERTH_HOLD_PATCH_ONLY" && only {
					return "1"
				}
				return env(k)
			}
			o, _ := startTestHoldOwner(t, r)
			staged, err := cache.Stage(t.Context(), bindings[1])
			requirePatchStep(t, err)
			defer staged.Body.Close()
			if staged.Bytes < 14<<20 {
				t.Fatal("archive too small", staged.Bytes)
			}
			t.Logf("cached archive bytes: %d", staged.Bytes)
			manifest, err := assistpatch.Empty().Manifest("run", base, "native", "uid").Encode()
			requirePatchStep(t, err)
			payload, err := commitArchivePayload(t.Context(), staged.Body, manifest)
			requirePatchStep(t, err)
			var diagnostic bytes.Buffer
			if rc := r.client(t.Context(), liveCheckoutArgs("stage-commit", fix, "1"), HoldIO{In: payload, Out: io.Discard, Err: &diagnostic}); rc != 0 {
				t.Fatal("stage", rc, diagnostic.String())
			}
			assertLiveCommitDispatch(t, r, o, fix)
		})
	}
}
