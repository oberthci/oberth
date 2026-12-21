package argojob

import (
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOberthPathSurvivesPatchAndResume(t *testing.T) {
	for _, operation := range []string{"preview", "capture"} {
		t.Run(operation, func(t *testing.T) {
			f := newPatchFixture(t)
			h, root := f.hold(t, "a", f.base, nil)
			if err := os.MkdirAll(filepath.Join(root, ".oberth"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, ".oberth", "notes.txt"), []byte("fix"), 0644); err != nil {
				t.Fatal(err)
			}
			var capture assistpatch.Capture
			err := f.e.patchRPC(t.Context(), h, operation, &capture)
			p := publicerr.Classify(err)
			if err == nil || p.Reason() != "patch includes .oberth files" || !strings.Contains(p.Detail, ".oberth/notes.txt") {
				t.Fatalf("lost first path through helper %s: %v / %s", operation, err, p.Detail)
			}
		})
	}
}

func TestOberthPathDetailSurvivesHelperProtocol(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".oberth"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".oberth", "notes.txt"), []byte("fix"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := assistpatch.CollectSource(t.Context(), root, assistpatch.Snapshot{}, assistpatch.SourcePolicy{})
	original := publicerr.Classify(err)
	for _, op := range []string{"preview", "capture"} {
		e := newTestExecutor(t, Config{Pods: boundsReplyPods{frame: holdFrame{Type: "refused", Reason: original.Reason(), Detail: original.Detail}}})
		h := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1, PodUID: "pod"}, PodName: "held"}
		p := publicerr.Classify(e.patchRPC(t.Context(), h, op, nil))
		if p.Reason() != "patch includes .oberth files" || p.Detail != original.Detail || !strings.Contains(p.Detail, ".oberth/notes.txt") {
			t.Fatalf("%s lost path: %s / %s", op, p.Reason(), p.Detail)
		}
	}
}
