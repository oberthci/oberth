package argojob

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"os"
	"path/filepath"
	"testing"
)

type rvCapturePause struct {
	*patchPods
	entered, release chan struct{}
}

func (p *rvCapturePause) Exec(ctx context.Context, q ExecRequest) error {
	err := p.patchPods.Exec(ctx, q)
	if err == nil && len(q.Command) > 1 && q.Command[1] == "capture" {
		close(p.entered)
		select {
		case <-p.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}
func TestRVReclaimEndBeforeLastSave(t *testing.T) {
	f := newPatchFixture(t)
	dir := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(dir)
	a, firstRoot := f.hold(t, "a", f.base, nil)
	patchTestOK(t, os.WriteFile(filepath.Join(firstRoot, "a"), []byte("first repair\n"), 0644))
	patchTestOK(t, f.fold(t, a))
	old, err := f.runs.AssistPatchHead(t.Context(), f.binding.RunID)
	patchTestOK(t, err)
	archive, manifest := f.deliver(t, "b")
	h, root := f.hold(t, "b", archive, manifest)
	patchTestOK(t, os.WriteFile(filepath.Join(root, "a"), []byte("last repair\n"), 0644))
	pause := &rvCapturePause{patchPods: f.pods, entered: make(chan struct{}), release: make(chan struct{})}
	f.e.config.Pods = pause
	done := make(chan error, 1)
	go func() { done <- f.fold(t, h) }()
	<-pause.entered
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	patchTestOK(t, err)
	err = f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed})
	patchTestOK(t, err)
	for i := 1; i < 256; i++ {
		patchTestOK(t, os.WriteFile(filepath.Join(dir, fmt.Sprint("occupied-", i)), nil, 0600))
	}
	s, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{"new": {File: assistpatch.File{Data: []byte("incoming\n")}}}}, nil, nil)
	patchTestOK(t, err)
	rec := assistpatch.Recovery{Manifest: s.Manifest("incoming", "commit", "native", "pod"), Files: s.Overlay}
	saveErr := f.e.config.PatchStore.SaveRetaining(t.Context(), assistpatch.EmptyChain(), rec, f.e.endedPatch)
	close(pause.release)
	foldErr := <-done
	_, loadErr := assistpatch.NewCheckpoints(dir).Load(t.Context(), r.ID, old.AfterDigest)
	if loadErr != nil {
		t.Fatalf("durable prior head lost while final capture was in flight: incoming=%v final=%v recovery=%v", saveErr, foldErr, loadErr)
	}
}
