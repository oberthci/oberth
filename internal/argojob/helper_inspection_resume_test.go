package argojob

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestResumeStopsSourceInspection(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("reviewable fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(f.pods.runtimes["a"].root, "hold.sock")
	request := holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "printf ready; exec sleep 60"}}
	_, next := sendHold(t, socket, request)
	if frame := next(); frame.Type != "out" || string(frame.Data) != "ready" {
		t.Fatal(frame)
	}
	command := append(holdOperation(h, "exec", "second"), "--timeout-ms", "1000", "--", "true")
	_, err := f.e.relayHold(t.Context(), h, ExecRequest{Command: command}, DefaultExecOutput)
	checkInspectionBusy(t, err)
	_, err = f.e.readHoldPreview(t.Context(), h)
	checkInspectionBusy(t, err)
	if err := f.fold(t, h); err != nil {
		t.Fatal("resume did not capture", err)
	}
	if frame := finalHold(t, next); frame.Type != "closed" {
		t.Fatal("inspection was not stopped", frame)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || r.Assistance.Cycles[0].Cause == "patch_blocked" || r.Assistance.Patch.State != "sealed" {
		t.Fatal(r.Assistance, err)
	}
	_, rerun := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
	if frame := finalHold(t, rerun); frame.Type != "rerunning" {
		t.Fatal(frame)
	}
}

func checkInspectionBusy(t *testing.T, err error) {
	t.Helper()
	p := publicerr.Classify(err)
	if p.Code() != publicerr.Conflict || p.Reason() != "source inspection is still running" || p.Remedy() != "Wait for the inspection to finish, then try again." {
		t.Fatal("wrong refusal", err, p)
	}
}

func TestInspectionBusyReaders(t *testing.T) {
	f := holdFrame{Type: "refused", Refusal: model.HoldGitInspectionActive, Generation: 1, OperationID: "resume"}
	checkInspectionBusy(t, patchRPCFailure(f, true))
	checkInspectionBusy(t, appliedPatchRefusal(f))
	checkInspectionBusy(t, holdInputRefusal(f, model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1}}, "resume"))
}

func TestInspectionWithoutGitChangesSkipsSweep(t *testing.T) {
	r, _ := sourceInspectionRuntime(t)
	r.inspectCleanup = func(context.Context) (func(context.Context) error, error) {
		return func(context.Context) error { t.Error("unchanged exec swept processes"); return nil }, nil
	}
	_, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "read", Op: "exec", Argv: []string{"true"}})
	if frame := finalHold(t, next); frame.Type != "exit" {
		t.Fatal(frame)
	}
}

func TestSubmittedResumeStopsSourceInspection(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	socket := filepath.Join(f.pods.runtimes["a"].root, "hold.sock")
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "printf ready; exec sleep 60"}})
	if frame := next(); frame.Type != "out" {
		t.Fatal(frame)
	}
	if err := submitFixturePatch(t, f, h.PodName, recoveryPatch); err != nil {
		t.Fatal(err)
	}
	if frame := finalHold(t, next); frame.Type != "closed" {
		t.Fatal(frame)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "fixed\n", "b": "C b\n"})
}

// Another caller's exec can start between a refused resume and its revert.
func TestRefusedResumeRevertsDuringInspection(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	change := assistpatch.Change{Before: assistpatch.File{Data: []byte("C a\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed\n")}}
	if err := f.e.applyHeldPatch(t.Context(), h, assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": change}}); err != nil {
		t.Fatal(err)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "fixed\n"})
	socket := filepath.Join(f.pods.runtimes["a"].root, "hold.sock")
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "printf ready; exec sleep 60"}})
	if frame := next(); frame.Type != "out" {
		t.Fatal(frame)
	}
	if err := f.e.patchRPC(t.Context(), h, "revert", nil); err != nil {
		t.Fatal("running exec kept a refused patch in the held tree", err)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "C a\n"})
	_, err := f.e.readHoldPreview(t.Context(), h)
	checkInspectionBusy(t, err)
	// End the exec here: its Git check writes below the runtime root until it replies.
	_, capture := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "capture", Op: "capture"})
	finalHold(t, capture)
	finalHold(t, next)
}

func TestCaptureRestoresRunningInspectionGit(t *testing.T) {
	r, repo := sourceInspectionRuntime(t)
	path := filepath.Join(repo.Work, ".git", "config")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r.start = func(argv []string, input string) (*inspection, error) {
		if err := os.WriteFile(path, []byte("[core]\n bare = true\n"), 0600); err != nil {
			return nil, err
		}
		return startInspection(argv, input)
	}
	_, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "printf ready; exec sleep 60"}})
	if frame := next(); frame.Type != "out" {
		t.Fatal(frame)
	}
	_, capture := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "capture", Op: "capture"})
	if frame := finalHold(t, capture); frame.Type != "exit" {
		t.Fatal(frame)
	}
	if frame := finalHold(t, next); frame.Refusal != model.HoldGitChangesUndone {
		t.Fatal(frame)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("capture left Git changes", err)
	}
}

func TestSealedSubmittedResumeStopsSourceInspection(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := submitFixturePatch(t, f, h.PodName, recoveryPatch); err != nil {
		t.Fatal(err)
	}
	if err := f.e.patchRPC(t.Context(), h, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(f.pods.runtimes["a"].root, "hold.sock")
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "printf ready; exec sleep 60"}})
	if frame := next(); frame.Type != "out" {
		t.Fatal(frame)
	}
	if err := submitFixturePatch(t, f, h.PodName, recoveryPatch); err != nil {
		t.Fatal(err)
	}
	if frame := finalHold(t, next); frame.Type != "closed" {
		t.Fatal(frame)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "fixed\n", "b": "C b\n"})
}
