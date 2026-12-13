package argojob_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPatchMissingSelectedHoldNamesCombinedRead(t *testing.T) {
	for _, held := range []bool{true, false} {
		t.Run(map[bool]string{true: "held", false: "none"}[held], func(t *testing.T) {
			f, e := patchNative(t)
			want := "Read the combined patch from a held step: oberth run patch <run> --step <step>."
			if !held {
				f.config.Cache.(*fake.Cache).PodObjects = nil
				want = "No step is held now; read the patch after the run ends: oberth run patch <run>."
			}
			_, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: "lint"})
			if err == nil {
				t.Fatal("non-held step unexpectedly selected")
			}
			p := publicerr.Classify(err)
			if p.ID != "assist_patch" || p.Remedy() != want || len(p.Reason()) > 80 || len(p.Remedy()) > 120 {
				t.Fatalf("selected-step refusal has no usable remedy: %q / %q", p.Reason(), p.Remedy())
			}
			patchAdviceWorks(t, f, e, held)
		})
	}
}

func TestPatchRunningWithoutHoldNamesTerminalRead(t *testing.T) {
	f, e := patchNative(t)
	f.config.Cache.(*fake.Cache).PodObjects = nil
	page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	p := publicerr.Classify(err)
	if err == nil || page.Patch != "" || p.Reason() != "Patch is readable after the run ends." || p.Remedy() != "Read the patch after the run ends: oberth run patch <run>." || strings.ContainsAny(err.Error(), "\r\n") {
		t.Fatal("running patch read needs a truthful next step", page, err)
	}
	if f.writes != 0 || f.dispatches != 0 {
		t.Fatal("patch read changed execution", f.writes, f.dispatches)
	}
}

// The advised held-step read answers; a live run without holds refuses every read.
func patchAdviceWorks(t *testing.T, f *liveResumeFixture, e *argojob.Executor, held bool) {
	t.Helper()
	if !held {
		if _, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{}); err == nil {
			t.Fatal("live run without holds unexpectedly readable")
		}
		return
	}
	got, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: f.request.Hold.Step})
	if err != nil || !strings.Contains(got.Patch, "reviewable edit") {
		t.Fatal("recommended held-step read failed", got, err)
	}
}
