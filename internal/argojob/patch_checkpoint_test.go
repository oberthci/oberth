package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkpointFixture(t *testing.T) (*patchFixture, string) {
	t.Helper()
	f := newPatchFixture(t)
	directory := filepath.Join(t.TempDir(), "patches")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("durable fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	return f, directory
}

func TestAssistCheckpointRestartWithoutHeldPod(t *testing.T) {
	f, directory := checkpointFixture(t)
	config := f.e.config
	config.PatchStore = assistpatch.NewCheckpoints(directory)
	f.e = New(config)
	// This fixture has no native cache or Workflow client: recovery must not
	// consult a Pod, including the stale manifest on the original producer.
	archive, manifest := f.deliver(t, "next")
	root := unpackPatchArchive(t, archive)
	b, err := os.ReadFile(filepath.Join(root, "a"))
	if err != nil || string(b) != "durable fix\n" {
		t.Fatal("restart lost sealed overlay", string(b), err)
	}
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || m.Version != 1 || m.Files["a"].Digest == "" {
		t.Fatal("restart lost checkpoint manifest", m, err)
	}
}

func TestAssistCheckpointTerminalRestart(t *testing.T) {
	f, directory := checkpointFixture(t)
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunPassed
	f.runs.SeedRun(r)
	config := f.e.config
	config.PatchStore = assistpatch.NewCheckpoints(directory)
	e := New(config)
	got, err := e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(got.Patch, "+durable fix\n") || got.Metadata.Digest != r.Assistance.Patch.Digest {
		t.Fatal("terminal restart lost sealed patch", got, err)
	}
	f.e = e
	checkTerminalPatchBinding(t, f)
	e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		return [][]byte{[]byte("durable fix")}, nil
	}
	got, err = e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Limit: 1})
	if err == nil || got.Patch != "" {
		t.Fatal("recovered bytes bypassed current secret check", got, err)
	}
}

func TestAssistCheckpointRefusesBeforeSealing(t *testing.T) {
	for _, mode := range []string{"write", "secret", "secret-unavailable"} {
		t.Run(mode, func(t *testing.T) { checkRefusedCheckpoint(t, mode) })
	}
}

func checkRefusedCheckpoint(t *testing.T, mode string) {
	t.Helper()

	f := newPatchFixture(t)
	directory := filepath.Join(t.TempDir(), "patches")
	if mode == "write" {
		if err := os.WriteFile(directory, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.e.config.PatchStore = assistpatch.NewCheckpoints(directory)
	f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		if mode == "secret-unavailable" {
			return nil, errors.New("synthetic secret diagnostic")
		}
		return [][]byte{[]byte("synthetic run secret")}, nil
	}
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("synthetic run secret\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if mode == "write" {
		f.e.config.PatchSecrets = nil
	}
	err := f.fold(t, h)
	if err == nil || strings.Contains(err.Error(), "synthetic") {
		t.Fatal("unsafe checkpoint sealed or disclosed secret", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || r.Assistance.Patch.State == "sealed" {
		t.Fatal("failed persistence advanced sealed metadata", r.Assistance, err)
	}
	assertPreviewOpen(t, f.pods.owners["a"])
}

func TestAssistCheckpointRejectsCorruptRecovery(t *testing.T) {
	for _, mode := range []string{"run", "commit", "native", "pod", "version", "digest", "files", "bytes", "chain"} {
		t.Run(mode, func(t *testing.T) {
			f, directory := checkpointFixture(t)
			path := filepath.Join(directory, sourcecontract.Digest([]byte("patch-run"))+".json")
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var records []assistpatch.Recovery
			if err = json.Unmarshal(body, &records); err != nil {
				t.Fatal(err)
			}
			corruptCheckpoint(&records[0], mode)
			body, err = json.Marshal(records)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, body, 0600); err != nil {
				t.Fatal(err)
			}
			r, _ := f.runs.Run(t.Context(), "patch-run")
			r.Status = stepmodel.RunPassed
			f.runs.SeedRun(r)
			got, err := New(f.e.config).RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
			if err == nil || got.Patch != "" || len(got.Metadata.Files) != 0 {
				t.Fatal("corrupt checkpoint disclosed patch", got, err)
			}
		})
	}
}

func corruptCheckpoint(r *assistpatch.Recovery, mode string) {
	switch mode {
	case "run":
		r.Manifest.Run = "other"
	case "commit":
		r.Manifest.Commit = "other"
	case "native":
		r.Manifest.NativeUID = "other"
	case "pod":
		r.Manifest.PodUID = "other"
	case "version":
		r.Manifest.Version++
	case "digest":
		r.Manifest.Patch = strings.Repeat("d", 64)
	case "files":
		r.Manifest.Files = map[string]assistpatch.Stamp{}
	case "bytes":
		r.Files["a"] = assistpatch.File{Data: []byte("different bytes\n")}
	case "chain":
		r.Manifest.Chain = strings.Repeat("e", 64)
	}
}

type checkpointRuns = Runs

type rejectedPatchCheckpoint struct{ checkpointRuns }

func (s rejectedPatchCheckpoint) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if q.Cycle != nil && q.Cycle.Operation == "checkpoint" && q.Cycle.Patch != nil && q.Cycle.Patch.State == "sealed" {
		return errors.New("checkpoint transaction failed")
	}
	return s.checkpointRuns.Assist(ctx, a, q)
}

func TestAssistCheckpointUncommittedCandidateCannotReplaceHead(t *testing.T) {
	f, _ := checkpointFixture(t)
	archive, manifest := f.deliver(t, "b")
	h, root := f.hold(t, "b", archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "b"), []byte("uncommitted edit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.e.config.Runs = rejectedPatchCheckpoint{f.runs}
	if err := f.fold(t, h); err == nil {
		t.Fatal("failed checkpoint was accepted")
	}
	assertPreviewOpen(t, f.pods.owners["b"])
	f.e = New(f.e.config)
	archive, _ = f.deliver(t, "next")
	root = unpackPatchArchive(t, archive)
	for path, want := range map[string]string{"a": "durable fix\n", "b": "C b\n"} {
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(got) != want {
			t.Fatal("uncommitted candidate authorized delivery", path, string(got), err)
		}
	}
}

func TestAssistCheckpointCleanupRemovesBytes(t *testing.T) {
	for _, mode := range []string{"collection", "native-loss"} {
		t.Run(mode, func(t *testing.T) { checkCheckpointCleanup(t, mode) })
	}
}

func checkCheckpointCleanup(t *testing.T, mode string) {
	t.Helper()
	f, directory := checkpointFixture(t)
	r, _ := f.runs.Run(t.Context(), "patch-run")
	r.Status = stepmodel.RunPassed
	f.runs.SeedRun(r)
	tracking := &tracking{binding: f.binding}
	if mode == "native-loss" {
		tracking.lost = true
		f.e.observationSucceeded(t.Context(), tracking)
	} else if err := f.e.settleArchive(t.Context(), tracking, &wf.Workflow{}); err != nil || !tracking.settled {
		t.Fatal("collection did not settle", err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatal("collection retained private bytes", entries, err)
	}
	got, err := New(f.e.config).RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err == nil || got.Patch != "" {
		t.Fatal("collected patch resurrected", got, err)
	}
}

func TestAssistCheckpointReleaseOrderSurvivesRestart(t *testing.T) {
	f := newPatchFixture(t)
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	a, first := f.hold(t, "a", f.base, nil)
	b, second := f.hold(t, "b", f.base, nil)
	for root, path := range map[string]string{first: "a", second: "b"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte("fix "+path+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.fold(t, b); err != nil {
		t.Fatal(err)
	}
	f.e = New(f.e.config)
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	f.e = New(f.e.config)
	archive, _ := f.deliver(t, "next")
	root := unpackPatchArchive(t, archive)
	for _, path := range []string{"a", "b"} {
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(got) != "fix "+path+"\n" {
			t.Fatal("release order lost sealed bytes", path, string(got), err)
		}
	}
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil || r.Assistance.Patch.Version != 1 {
		t.Fatal("sequence overrode fold order", r.Assistance.Patch, err)
	}
}
