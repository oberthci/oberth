package argojob

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestPatchExportStorageCannotRefuseSeal(t *testing.T) {
	f := newPatchFixture(t)
	directory := filepath.Join(t.TempDir(), "checkpoints")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	padding, err := os.CreateTemp(directory, "occupied-")
	if err != nil {
		t.Fatal(err)
	}
	if err := padding.Truncate(assistpatch.GlobalBytes - 512<<10); err != nil {
		t.Fatal(err)
	}
	if err := padding.Close(); err != nil {
		t.Fatal(err)
	}
	h, root := f.hold(t, "a", f.base, nil)
	repair := strings.Repeat("repair\n", 32<<10)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte(repair), 0644); err != nil {
		t.Fatal(err)
	}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	var note string
	q := HoldResumeRequest{Binding: f.binding, Hold: h, ExportNote: func(value string) { note = value }}
	if err := f.e.foldHeldPatch(t.Context(), q, w); err != nil {
		t.Fatal("optional bytes refused the repair", err)
	}
	if note != `Step "a": patch export storage reclaimed.` {
		t.Fatal("accepted repair hid storage restriction", note)
	}
	cfg := f.e.config
	cfg.PatchStore = assistpatch.NewCheckpoints(directory)
	f.e = New(cfg)
	archive, _ := f.deliver(t, "b")
	got, err := os.ReadFile(filepath.Join(unpackPatchArchive(t, archive), "a"))
	if err != nil || string(got) != repair {
		t.Fatal("reclaimed export lost source recovery", err)
	}
}
