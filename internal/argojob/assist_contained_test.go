package argojob

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

func TestAssistContainedFileHunksResume(t *testing.T) {
	for _, mode := range []bool{false, true} {
		name := "separate hunks"
		if mode {
			name = "content within content and mode"
		}
		t.Run(name, func(t *testing.T) {
			f, a, b := containedPatchHolds(t, mode)
			first := samePatchPage(t, f)
			checkSamePatchPreview(t, f, b, first.Patch)
			if err := f.fold(t, b); err != nil {
				t.Fatal("contained same-file edit refused", err)
			}
			second := samePatchPage(t, f)
			want := first.Metadata
			want.Version = 2
			if first.Patch != second.Patch || !reflect.DeepEqual(second.Metadata, want) {
				t.Fatal("contained hunks changed accepted patch", first, second)
			}
			checkSamePatchRecovery(t, f, b, second)
			checkSamePatchResume(t, f, a)
			checkSamePatchResume(t, f, b)
		})
	}
}

func containedPatchHolds(t *testing.T, mode bool) (*patchFixture, model.LiveHold, model.LiveHold) {
	t.Helper()
	f := newPatchFixture(t)
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	base := "old first\nkeep 1\nkeep 2\nkeep 3\nkeep 4\nkeep 5\nkeep 6\nkeep 7\nold last\n"
	f.base = patchArchive(t, map[string]string{"a": base, "b": "C b\n"})
	a, ra := f.hold(t, "a", f.base, nil)
	b, rb := f.hold(t, "b", f.base, nil)
	partial := strings.Replace(base, "old first", "same fix", 1)
	accepted := strings.Replace(partial, "old last", "other fix", 1)
	if mode {
		accepted = partial
	}
	for root, data := range map[string]string{ra: accepted, rb: partial} {
		if err := os.WriteFile(filepath.Join(root, "a"), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if mode {
		if err := os.Chmod(filepath.Join(ra, "a"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	return f, a, b
}

func TestAssistContainedRecaptureKeepsExactPatch(t *testing.T) {
	f, _, b := containedPatchHolds(t, false)
	if err := f.fold(t, b); err != nil {
		t.Fatal(err)
	}
	sealed := samePatchPage(t, f)
	if err := f.e.patchRPC(t.Context(), b, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.pods.owners[b.PodName].sourceRoot(), "b")
	if err := os.WriteFile(path, []byte("unreviewed extra edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, b); err == nil {
		t.Fatal("extra edit authorized under contained checkpoint")
	}
	checkUnsealedDispatch(t, f, b)
	if after := samePatchPage(t, f); !reflect.DeepEqual(sealed, after) {
		t.Fatal("recapture changed retained evidence", sealed, after)
	}
}
