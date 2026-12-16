package argojob

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestAssistParallelSamePatchResumes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		contained bool
	}{{"identical", false}, {"contained", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f, a, b := samePatchHolds(t, tc.contained)
			first := samePatchPage(t, f)
			if tc.contained && (strings.Count(first.Patch, "+other fix\n") != 1 || !reflect.DeepEqual(first.Metadata.Files, []string{"a", "b"})) {
				t.Fatal("first combined patch omitted the containing edit", first)
			}
			checkSamePatchPreview(t, f, b, first.Patch)
			if err := f.fold(t, b); err != nil {
				t.Fatal("already accepted sibling patch refused", err)
			}
			second := samePatchPage(t, f)
			want := first.Metadata
			want.Version = 2
			if second.Patch != first.Patch || !reflect.DeepEqual(second.Metadata, want) {
				t.Fatal("combined patch changed for duplicate or contained fix", first, second)
			}
			checkSamePatchRecovery(t, f, b, second)
			checkSamePatchResume(t, f, a)
			checkSamePatchResume(t, f, b)
		})
	}
}

func checkSamePatchResume(t *testing.T, f *patchFixture, h model.LiveHold) {
	t.Helper()
	o := f.pods.owners[h.PodName]
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: h.Generation, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" || len(o.dispatch) != 1 {
		t.Fatal("parallel fix did not resume", h.Step, frame)
	}
}

func samePatchHolds(t *testing.T, contained bool) (*patchFixture, model.LiveHold, model.LiveHold) {
	t.Helper()
	f := newPatchFixture(t)
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	a, ra := f.hold(t, "a", f.base, nil)
	b, rb := f.hold(t, "b", f.base, nil)
	for _, root := range []string{ra, rb} {
		if err := os.WriteFile(filepath.Join(root, "a"), []byte("same fix\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if contained {
		if err := os.WriteFile(filepath.Join(ra, "b"), []byte("other fix\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	return f, a, b
}

func checkSamePatchPreview(t *testing.T, f *patchFixture, h model.LiveHold, patch string) {
	t.Helper()
	var capture assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "preview", &capture); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	err = f.e.patches.With(t.Context(), h.RunID, func(s *assistpatch.State, _ bool) error {
		preview, err := f.e.composeHeldPatch(t.Context(), r, *s, heldCapture{sequence: 2, capture: capture})
		if err == nil && string(preview.Patch) != patch {
			t.Fatal("preview changed accepted patch", string(preview.Patch))
		}
		return err
	})
	if err != nil {
		t.Fatal("preview refused already accepted sibling patch", err)
	}
	assertPreviewOpen(t, f.pods.owners[h.PodName])
}

func samePatchPage(t *testing.T, f *patchFixture) assistpatch.PageResult {
	t.Helper()
	var page assistpatch.PageResult
	err := f.e.patches.With(t.Context(), f.binding.RunID, func(s *assistpatch.State, _ bool) error {
		r, err := f.runs.Run(t.Context(), f.binding.RunID)
		if err != nil {
			return err
		}
		if err := f.e.restorePatch(t.Context(), f.binding, r, s); err != nil {
			return err
		}
		page, err = assistpatch.Page(*s, assistpatch.ReadRequest{}, nil)
		if err == nil && !reflect.DeepEqual(page.Metadata, r.Assistance.Patch) {
			t.Fatal("run metadata lost combined patch binding", page.Metadata, r.Assistance.Patch)
		}
		return err
	})
	if err != nil || strings.Count(page.Patch, "+same fix\n") != 1 || page.Metadata.Digest != sourcecontract.Digest([]byte(page.Patch)) || page.Metadata.Size != int64(len(page.Patch)) {
		t.Fatal("combined patch bytes and metadata diverged", page, err)
	}
	return page
}

func checkSamePatchRecovery(t *testing.T, f *patchFixture, h model.LiveHold, page assistpatch.PageResult) {
	t.Helper()
	// Rebuild the combined patch from its checkpoint without the in-memory overlay.
	f.e = newTestExecutor(t, f.e.config)
	recovered := samePatchPage(t, f)
	if recovered.Patch != page.Patch || !reflect.DeepEqual(recovered.Metadata, page.Metadata) {
		t.Fatal("restart lost exact combined patch", page, recovered)
	}
	// A lost save acknowledgment must re-seal this sibling against that same patch.
	if err := f.e.patchRPC(t.Context(), h, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("identical sealed capture failed to recover", err)
	}
}

func TestAssistSamePatchRecaptureBindsCombinedPatch(t *testing.T) {
	f, _, b := samePatchHolds(t, false)
	if err := f.fold(t, b); err != nil {
		t.Fatal(err)
	}
	sealed := samePatchPage(t, f)
	if err := f.e.patchRPC(t.Context(), b, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	// This extra edit would fold cleanly but is outside the sealed combined patch.
	if err := os.WriteFile(filepath.Join(f.pods.owners[b.PodName].sourceRoot(), "b"), []byte("unreviewed extra fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, b); err == nil {
		t.Fatal("changed combined patch authorized by a duplicate fix")
	}
	checkUnsealedDispatch(t, f, b)
	after := samePatchPage(t, f)
	if !reflect.DeepEqual(after, sealed) {
		t.Fatal("refused capture changed retained evidence", sealed, after)
	}
}
