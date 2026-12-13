package argojob

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestPatchExportPublishedBodiesCannotRefuseNextResume(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "restart"}[restart], func(t *testing.T) { checkPublishedExportSeal(t, restart) })
	}
}

func checkPublishedExportSeal(t *testing.T, restart bool) {
	t.Helper()
	f := newPatchFixture(t)
	directory := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte(strings.Repeat("before\n", 32<<10)), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	fillPublishedExportHeadroom(t, f, directory)
	if restart {
		cfg := f.e.config
		cfg.PatchStore = assistpatch.NewCheckpoints(directory)
		f.e = New(cfg)
	}
	archive, manifest := f.deliver(t, "b")
	next, root := f.hold(t, "b", archive, manifest)
	repair := strings.Repeat("after!\n", 32<<10)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte(repair), 0644); err != nil {
		t.Fatal(err)
	}
	var note string
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{next.NodeID: {TemplateName: "leaf"}}}}
	q := HoldResumeRequest{Binding: f.binding, Hold: next, ExportNote: func(value string) { note = value }}
	if err := f.e.foldHeldPatch(t.Context(), q, w); err != nil {
		t.Fatal("published export bodies refused resume sealing", err)
	}
	if !strings.Contains(note, `Step "b": patch export storage reclaimed.`) {
		t.Fatal("resume lost its storage restriction note", note)
	}
	assertPublishedCapacityResume(t, f, next)
	cfg := f.e.config
	cfg.PatchStore = assistpatch.NewCheckpoints(directory)
	f.e = New(cfg)
	recovered, _ := f.deliver(t, "next")
	got, err := os.ReadFile(filepath.Join(unpackPatchArchive(t, recovered), "a"))
	if err != nil || string(got) != repair {
		t.Fatal("reclaimed published export lost next source", err)
	}
}

func fillPublishedExportHeadroom(t *testing.T, f *patchFixture, directory string) {
	t.Helper()
	head, err := f.runs.AssistPatchHead(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := f.e.config.PatchStore.Load(t.Context(), "patch-run", head.AfterDigest)
	if err != nil || len(rec.ExportParts["a"].Files) == 0 {
		t.Fatal("first seal did not publish optional bodies", err)
	}
	rec.ExportParts, rec.CheckedDigest = nil, ""
	source, err := json.Marshal([]assistpatch.Recovery{rec})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, assistpatch.CheckpointName("patch-run")))
	if err != nil {
		t.Fatal(err)
	}
	padding, err := os.Create(filepath.Join(directory, "occupied.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := padding.Truncate(assistpatch.GlobalBytes - info.Size() - int64(len(source)) - 4096); err != nil {
		t.Fatal(err)
	}
	if err := padding.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertPublishedCapacityResume(t *testing.T, f *patchFixture, h model.LiveHold) {
	t.Helper()
	output := &boundedOutput{limit: 4096}
	err := f.e.execHold(t.Context(), ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, "rerun", "resume-pressure"), Out: io.Discard, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if err != nil || !ok || frame.Type != "rerunning" || !holdReplyMatches(frame, h, "resume-pressure") {
		t.Fatal("checkpoint did not resume the held helper", err, frame)
	}
}
