package argojob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistRerunRejectsWriteAfterCapture(t *testing.T) {
	for _, change := range []string{"content", "mode", "deletion", "addition"} {
		t.Run(change, func(t *testing.T) {
			f := newPatchFixture(t)
			f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
			h, root := f.hold(t, "a", f.base, nil)
			if err := os.WriteFile(filepath.Join(root, "a"), []byte("reviewed fix\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := f.fold(t, h); err != nil {
				t.Fatal(err)
			}
			var err error
			switch change {
			case "content":
				err = os.WriteFile(filepath.Join(root, "b"), []byte("unreviewed\n"), 0644)
			case "mode":
				err = os.Chmod(filepath.Join(root, "a"), 0755)
			case "deletion":
				err = os.Remove(filepath.Join(root, "a"))
			case "addition":
				err = os.WriteFile(filepath.Join(root, "new-source"), []byte("unreviewed\n"), 0644)
			}
			if err != nil {
				t.Fatal(err)
			}
			o := f.pods.owners["a"]
			_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
			if frame.Type != "refused" || frame.Refusal != "hold_source_changed" || len(o.dispatch) != 0 {
				t.Fatal("unreviewed source dispatched", frame)
			}
		})
	}
}

type lostPatchAck struct {
	checkpointRuns
	lost bool
}

func (s *lostPatchAck) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	err := s.checkpointRuns.Assist(ctx, a, q)
	if err == nil && !s.lost && q.Cycle != nil && q.Cycle.Operation == "checkpoint" && q.Cycle.Patch != nil && q.Cycle.Patch.State == "sealed" {
		s.lost = true
		return errors.New("save committed but acknowledgment lost")
	}
	return err
}

func TestAssistSealedCaptureRecoversLostSaveAck(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "matching", true: "changed"}[changed], func(t *testing.T) {
			f, h, path := lostAckFixture(t)
			if changed {
				if err := os.WriteFile(path, []byte("unreviewed\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := f.fold(t, h)
			if changed {
				checkBlockedRecapture(t, f, h, err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertSourceCaptured(t, f.pods.owners["a"], true)
		})
	}
}

func lostAckFixture(t *testing.T) (*patchFixture, model.LiveHold, string) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	path := filepath.Join(root, "a")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
	if err := os.WriteFile(path, []byte("reviewed fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.e.config.Runs = &lostPatchAck{checkpointRuns: f.runs}
	if err := f.fold(t, h); err == nil {
		t.Fatal("lost acknowledgment accepted")
	}
	assertSourceCaptured(t, f.pods.owners["a"], false)
	return f, h, path
}

func assertSourceCaptured(t *testing.T, o *holdOwner, want bool) {
	t.Helper()
	o.mu.Lock()
	captured := o.captured
	o.mu.Unlock()
	if captured != want {
		t.Fatal("unexpected helper capture state", captured, "want", want)
	}
}

func checkBlockedRecapture(t *testing.T, f *patchFixture, h model.LiveHold, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("different capture recovered sealed patch")
	}
	cycle, readErr := f.runs.AssistCycle(t.Context(), patchCycleQuery(HoldResumeRequest{Binding: f.binding, Hold: h}))
	if readErr != nil || cycle.Cause != "source_unavailable" {
		t.Fatal("mismatch lacks durable cause", cycle, readErr)
	}
	assertSourceCaptured(t, f.pods.owners["a"], false)
	if err := os.WriteFile(filepath.Join(f.pods.owners["a"].sourceRoot(), "a"), []byte("reviewed fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err == nil {
		t.Fatal("blocked sealed cycle resumed after a later edit")
	}
}

func TestAssistLostSaveAckRecoversAfterEarlierPatch(t *testing.T) {
	f, _ := checkpointFixture(t)
	archive, manifest := f.deliver(t, "b")
	h, root := f.hold(t, "b", archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "b"), []byte("second reviewed fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.e.config.Runs = &lostPatchAck{checkpointRuns: f.runs}
	if err := f.fold(t, h); err == nil {
		t.Fatal("lost acknowledgment accepted")
	}
	before, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.fold(t, h); err != nil {
		t.Fatal("matching capture did not recover from prior chain", err)
	}
	after, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || before.Assistance.Patch.Digest != after.Assistance.Patch.Digest || before.Assistance.Patch.Version != after.Assistance.Patch.Version {
		t.Fatal("recovery advanced sealed cycle", before.Assistance, after.Assistance, err)
	}
	assertSourceCaptured(t, f.pods.owners["b"], true)
}

func TestAssistProcessSurvivorRefusesCaptureAndDispatch(t *testing.T) {
	for _, point := range []string{"capture", "rerun"} {
		t.Run(point, func(t *testing.T) {
			f := newPatchFixture(t)
			h, _ := f.hold(t, "a", f.base, nil)
			o := f.pods.owners["a"]
			if point == "rerun" {
				if err := f.fold(t, h); err != nil {
					t.Fatal(err)
				}
			}
			o.runtime.quiesce = func(context.Context) error { return assistpatch.Refuse("hold processes remain") }
			if point == "capture" {
				if err := f.fold(t, h); err == nil {
					t.Fatal("surviving process allowed capture")
				}
				assertSourceCaptured(t, o, false)
				return
			}
			_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
			if frame.Type != "refused" || frame.Refusal != "hold_processes_remain" || len(frame.Reason) > 40 || len(o.dispatch) > 0 {
				t.Fatal("surviving process allowed rerun", frame)
			}
		})
	}
}
