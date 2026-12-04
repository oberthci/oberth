package argojob

import (
	"bytes"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"os"
	"path/filepath"
	"testing"
)

func TestAssistUnsealedOwnerCannotUseSealedCycleToRerun(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("reviewed edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	// A save may commit durably but return an error. The server then unseals
	// the helper; a later resume still finds that cycle's durable sealed patch.
	if err := f.e.patchRPC(t.Context(), h, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("unreviewed edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err == nil {
		t.Fatal("changed capture recovered an older sealed patch")
	}
	checkUnsealedDispatch(t, f, h)
}

func TestAssistCaptureStateCannotComeFromPodFile(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	// No Pod file can supply the in-memory freeze consumed by rerun.
	for _, name := range []string{"captured", "sealed", "version", "rerun", "result.json"} {
		if err := os.WriteFile(filepath.Join(o.runtime.root, name), []byte(`{"captured":true,"version":1,"outcome":"passed"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("unreviewed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: h.Generation, OperationID: "resume", Op: "rerun"})
	if frame.Type != "refused" || len(o.dispatch) != 0 {
		t.Fatal("pod-written rerun state supplied a capture", frame)
	}
	// The ordinary capture path still seals, and its in-memory freeze permits rerun.
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	_, frame, _, _ = o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: h.Generation, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" || len(o.dispatch) != 1 {
		t.Fatal("server-captured source could not rerun", frame)
	}
}

func checkUnsealedDispatch(t *testing.T, f *patchFixture, h model.LiveHold) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	err := f.pods.Exec(t.Context(), ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, "rerun", "resume"), Out: &out, Err: &diagnostic})
	frame, _, ok := holdReply(diagnostic.Bytes())
	o := f.pods.owners[h.PodName]
	if err == nil || !ok || frame.Type != "refused" || len(o.dispatch) != 0 {
		t.Fatal("unsealed workspace dispatched under an older patch", frame, err)
	}
	refusal := holdInputRefusal(frame, h, "resume")
	if refusal == nil || publicerr.Classify(refusal).Reason() != "source capture required" {
		t.Fatal("capture refusal lost at dispatch decoder", refusal)
	}
}
