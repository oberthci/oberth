package argojob

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestLargeGeneratedPatchThroughHelperAndRestart(t *testing.T) {
	t.Parallel()
	f := newPatchFixture(t)
	files := map[string]string{}
	for name, size := range map[string]int{"generated/large.txt": 5 << 20, "generated/small.txt": 2 << 20} {
		files[name] = strings.Repeat(strings.Repeat("x", 63)+"\n", size/64)
	}
	f.base = patchArchive(t, files)
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
	h, root := f.hold(t, "a", f.base, nil)
	for name, body := range files {
		files[name] = "y" + body[1:]
		if err := os.WriteFile(filepath.Join(root, name), []byte(files[name]), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("large generated repair refused", err)
	}
	f.e = newTestExecutor(t, f.e.config)
	archive, manifest := f.deliver(t, "b")
	_, delivered := f.hold(t, "b", archive, manifest)
	for name, body := range files {
		got, err := os.ReadFile(filepath.Join(delivered, name))
		if err != nil || !bytes.Equal(got, []byte(body)) {
			t.Fatal("large repaired source lost after restart", name, err)
		}
	}
}

func TestPatchBoundDetailNativeHelper(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	name := "oberth-hold: generated.txt"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, assistpatch.MaxFile+1); err != nil {
		t.Fatal(err)
	}
	err := f.fold(t, h)
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != assistpatch.FileBoundsReason || !strings.Contains(p.Detail, `oberth-hold\x3a generated.txt`) || !strings.Contains(p.Detail, fmt.Sprintf("%d bytes; limit %d bytes", assistpatch.MaxFile+1, assistpatch.MaxFile)) || !strings.Contains(p.Remedy(), "Push") {
		t.Fatal("helper lost bounded file refusal", err)
	}
}

type boundsReplyPods struct {
	Pods
	frame holdFrame
}

func (p boundsReplyPods) Exec(_ context.Context, q ExecRequest) error {
	frame := p.frame
	frame.Generation, frame.OperationID = 1, q.Command[7]
	var wire bytes.Buffer
	if err := writeHoldFrame(&wire, frame); err != nil {
		return err
	}
	if err := readHoldFrame(&wire, &frame); err != nil {
		return err
	}
	finishHoldClient(frame, HoldIO{Err: q.Err}, false)
	return fmt.Errorf("helper refused")
}

func boundsRPC(t *testing.T, reason, detail string) error {
	t.Helper()
	e := newTestExecutor(t, Config{Pods: boundsReplyPods{frame: holdFrame{Type: "refused", Reason: reason, Detail: detail}}})
	h := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1, PodUID: "pod"}, PodName: "held"}
	return e.patchRPC(t.Context(), h, "capture", nil)
}

func TestPatchBoundDetailSurvivesHelper(t *testing.T) {
	root := t.TempDir()
	name := "oberth-hold: generated.txt"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, assistpatch.MaxFile+1); err != nil {
		t.Fatal(err)
	}
	_, err := assistpatch.CollectSource(t.Context(), root, assistpatch.Snapshot{}, assistpatch.SourcePolicy{})
	original := publicerr.Classify(err)
	p := publicerr.Classify(boundsRPC(t, original.Reason(), original.Detail))
	if p.Reason() != assistpatch.FileBoundsReason || p.Detail != original.Detail || !strings.Contains(p.Detail, `oberth-hold\x3a generated.txt`) || !strings.Contains(p.Remedy(), "Push") {
		t.Fatal("helper transport lost file bounds", p)
	}
}

func TestPatchBoundLongDetailTransport(t *testing.T) {
	detail := strings.Repeat("nested/", 570) + "generated.txt: size exceeds limit"
	p := publicerr.Classify(boundsRPC(t, assistpatch.FileBoundsReason, detail))
	if p.Reason() != assistpatch.FileBoundsReason || p.Detail != detail {
		t.Fatal("long repository path was lost", p.Reason(), len(p.Detail))
	}
}
