package argojob

import (
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	core "k8s.io/api/core/v1"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReviewI1989TrackedOutputPreserved(t *testing.T) {
	f := newPatchFixture(t)
	archive, manifest := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, manifest)
	o := f.pods.owners["a"]
	previous := o.runtime.env
	o.runtime.env = func(key string) string {
		if key == "OBERTH_HOLD_EXCLUDES" {
			return `["a"]`
		}
		return previous(key)
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("source fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var preview assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "preview", &preview); err != nil {
		t.Fatal(err)
	}
	if _, ok := preview.Changes["a"]; !ok {
		t.Error("preview silently omitted tracked source edit")
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Assistance.Patch.Files, []string{"a"}) {
		t.Fatalf("capture silently omitted tracked source edit: %+v", r.Assistance.Patch)
	}
}

func TestAssistPatchTrackedOutputManifestStaysScoped(t *testing.T) {
	f := newPatchFixture(t)
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Workflow = &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{
		Name: "leaf", Container: &core.Container{},
		Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "value", ValueFrom: &wf.ValueFrom{Path: "/work/src/a"}}}},
	}}}}
	f.runs.SeedRun(r)
	// Unrelated tracked paths must not consume the bounded helper manifest.
	files := map[string]string{"a": "C a\n", "b": "C b\n"}
	for i := 0; i < 80; i++ {
		files[fmt.Sprintf("%ssource%d", strings.Repeat("long-path/", 100), i)] = "source\n"
	}
	f.base = patchArchive(t, files)
	_, manifest := f.deliver(t, "a")
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || !reflect.DeepEqual(m.Tracked, []string{"a"}) {
		t.Fatal("tracked-output exceptions include unrelated source", m.Tracked, err)
	}
}
