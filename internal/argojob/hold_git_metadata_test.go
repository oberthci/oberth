package argojob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAssistGitMetadataRefusesCaptureAndRerun(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, point := range []string{"capture", "rerun"} {
			t.Run(point+map[bool]string{false: "/manifest", true: "/fallback"}[fallback], func(t *testing.T) {
				checkGitMetadataRefusal(t, point, fallback)
			})
		}
	}
}

func checkGitMetadataRefusal(t *testing.T, point string, fallback bool) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	if fallback {
		o.manifestErr = os.ErrNotExist
	}
	if point == "rerun" {
		if _, err := o.patchValue(t.Context(), "capture"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".git/config"), []byte("[core]\nfsmonitor = unreviewed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if point == "capture" {
		_, err := o.patchValue(t.Context(), "capture")
		if err == nil || publicerr.Classify(err).Reason() != "git metadata changed in hold" {
			t.Fatal("git metadata allowed capture", err)
		}
		return
	}
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
	if frame.Type != "refused" || frame.Reason != "git metadata changed in hold" || len(o.dispatch) != 0 {
		t.Fatal("git metadata allowed rerun", frame)
	}
}
