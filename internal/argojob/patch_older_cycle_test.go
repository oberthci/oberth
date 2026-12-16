package argojob

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

func sealLaterPatch(t *testing.T, f *patchFixture, step, body string) {
	t.Helper()
	if step == "c" {
		run, err := f.runs.Run(t.Context(), f.binding.RunID)
		if err != nil {
			t.Fatal(err)
		}
		run.Admission.Plan.Entries = append(run.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: step, Template: "leaf"})
		f.runs.SeedRun(run)
	}
	archive, manifest := f.deliver(t, step)
	h, root := f.hold(t, step, archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "b"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
}

func olderCycle(t *testing.T, f *patchFixture, h model.LiveHold) model.AssistCycle {
	t.Helper()
	cycle, err := f.runs.AssistCycle(t.Context(), patchCycleQuery(HoldResumeRequest{Binding: f.binding, Hold: h}))
	if err != nil {
		t.Fatal(err)
	}
	return cycle
}

// Port of the round-2 review scenario: the head's format differs from the
// original cycle's sealed format. Retry must bind that cycle's own identity.
func TestReleasedCheckpointOlderCycleRecapture(t *testing.T) {
	for _, tc := range []struct {
		name            string
		pruned, changed bool
	}{
		{"retained", false, false}, {"retained-changed", false, true},
		{"pruned", true, false}, {"pruned-changed", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := releasedCheckpointAfterSibling(t, tc.pruned)
			if tc.changed {
				root := p.f.pods.owners[p.hold.PodName].sourceRoot()
				if err := os.WriteFile(filepath.Join(root, "a"), []byte("unreviewed replacement\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			checkOlderCycleRecapture(t, p.f, p.hold, tc.changed)
		})
	}
}

func releasedCheckpointAfterSibling(t *testing.T, pruned bool) releasedPatchFixture {
	t.Helper()
	p := releasedCheckpoint(t)
	original := olderCycle(t, p.f, p.hold)
	sealLaterPatch(t, p.f, "b", "next fix\n")
	if pruned {
		sealLaterPatch(t, p.f, "c", "third fix\n")
	}
	if _, err := p.f.e.config.PatchStore.Load(t.Context(), p.hold.RunID, original.AfterDigest); (err != nil) != pruned {
		t.Fatal("checkpoint retention control", err)
	}
	headCycle, err := p.f.runs.AssistPatchHead(t.Context(), p.hold.RunID)
	if err != nil {
		t.Fatal(err)
	}
	head, err := p.f.e.config.PatchStore.Load(t.Context(), p.hold.RunID, headCycle.AfterDigest)
	if err != nil || head.Manifest.PatchFormat != assistpatch.PatchFormatUnified {
		t.Fatal("sibling did not seal in unified format", err)
	}
	return p
}

func checkOlderCycleRecapture(t *testing.T, f *patchFixture, h model.LiveHold, changed bool) {
	t.Helper()
	original := olderCycle(t, f, h)
	run, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if f.e.config.PatchStore != nil {
		f.e = newTestExecutor(t, f.e.config)
	}
	if err := f.e.patchRPC(t.Context(), h, "unseal", nil); err != nil {
		t.Fatal(err)
	}
	err = f.fold(t, h)
	after := olderCycle(t, f, h)
	if changed {
		if err == nil || after.Cause != "source_unavailable" {
			t.Fatal("changed older capture bypassed sealed identity", after.Cause, err)
		}
		checkUnsealedDispatch(t, f, h)
	} else {
		if err != nil {
			t.Fatalf("unchanged older cycle failed recapture: cause=%q: %v", after.Cause, err)
		}
		if !reflect.DeepEqual(after, original) {
			t.Fatal("recapture changed older sealed cycle", original, after)
		}
		checkSamePatchResume(t, f, h)
	}
	latest, readErr := f.runs.Run(t.Context(), h.RunID)
	if readErr != nil || !reflect.DeepEqual(latest.Assistance.Patch, run.Assistance.Patch) {
		t.Fatal("older retry changed current head", readErr)
	}
}

func TestAssistOlderCycleRecaptureSameFormat(t *testing.T) {
	for _, durable := range []bool{false, true} {
		name := "memory"
		if durable {
			name = "durable"
		}
		t.Run(name, func(t *testing.T) {
			f := newPatchFixture(t)
			if durable {
				f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
			}
			h, root := f.hold(t, "a", f.base, nil)
			if err := os.WriteFile(filepath.Join(root, "a"), []byte("durable fix\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := f.fold(t, h); err != nil {
				t.Fatal(err)
			}
			sealLaterPatch(t, f, "b", "next fix\n")
			sealLaterPatch(t, f, "c", "third fix\n")
			checkOlderCycleRecapture(t, f, h, false)
		})
	}
}

// A server upgraded from the preceding emitter-version implementation can have
// both formats on disk before the chain-to-format index was introduced.
func TestReleasedCheckpointOlderCycleWithoutFormatIndex(t *testing.T) {
	for _, advance := range []bool{false, true} {
		name := "retained"
		if advance {
			name = "pruned"
		}
		t.Run(name, func(t *testing.T) {
			p := releasedCheckpoint(t)
			sealLaterPatch(t, p.f, "b", "next fix\n")
			removeCheckpointFormatIndex(t, p)
			if advance {
				sealLaterPatch(t, p.f, "c", "third fix\n")
			}
			checkOlderCycleRecapture(t, p.f, p.hold, false)
		})
	}
}

func removeCheckpointFormatIndex(t *testing.T, p releasedPatchFixture) {
	t.Helper()
	head, err := p.f.runs.AssistPatchHead(t.Context(), p.hold.RunID)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := p.f.e.config.PatchStore.Load(t.Context(), p.hold.RunID, head.AfterDigest)
	if err != nil {
		t.Fatal(err)
	}
	rec.SealedFormats = nil
	body, err := json.Marshal([]assistpatch.Recovery{p.record, rec})
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, assistpatch.CheckpointName(p.hold.RunID)), body, 0600); err != nil {
		t.Fatal(err)
	}
	p.f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	p.f.e = newTestExecutor(t, p.f.e.config)
}
