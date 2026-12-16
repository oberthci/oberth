package argojob

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clockfake "k8s.io/utils/clock/testing"
)

func endedCheckpoint(t *testing.T, status stepmodel.RunStatus) (*patchFixture, string, *clockfake.FakeClock, *wf.Workflow) {
	t.Helper()
	f, dir := retainedCheckpointFixture(t)
	timer := clockfake.NewFakeClock(time.Unix(100, 0))
	f.e.config.Now = timer.Now
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = status, new(timer.Now())
	f.runs.SeedRun(r)
	b := &f.binding
	b.RepositoryID, b.Ref, b.Trigger = 1, "refs/heads/topic", "branch"
	b.Identity, b.SpecSHA256 = strings.Repeat("a", 64), strings.Repeat("b", 64)
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: b.Workflow.Name, Namespace: b.Workflow.Namespace, UID: types.UID(b.Workflow.UID), Labels: map[string]string{nativebinding.EngineLabel: nativebinding.EngineValue, nativebinding.RunLabel: b.RunID, nativebinding.RepositoryLabel: "1", nativebinding.CommitLabel: b.Revision.Commit, nativebinding.TriggerLabel: b.Trigger}, Annotations: map[string]string{nativebinding.RunIDAnnotation: b.RunID, nativebinding.RefAnnotation: b.Ref, nativebinding.IdentityAnnotation: b.SpecSHA256}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowSucceeded}, Spec: wf.WorkflowSpec{TTLStrategy: &wf.TTLStrategy{SecondsAfterCompletion: new(int32(0))}}}
	return f, dir, timer, w
}

func retainedCheckpointFixture(t *testing.T) (*patchFixture, string) {
	t.Helper()
	f := newPatchFixture(t)
	base := assistpatch.File{Data: []byte("C a\n")}
	s, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: base.Stamp(), File: assistpatch.File{Data: []byte("durable fix\n")}}}}, map[string]assistpatch.File{"a": base}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Assistance = model.AssistHistory{Count: 1, Patch: s.Metadata, Cycles: []model.AssistCycle{{Sequence: 1, PodUID: "uid-a", BeforeDigest: assistpatch.EmptyChain(), AfterDigest: s.Chain, Patch: s.Metadata}}}
	f.runs.SeedRun(r)
	dir := filepath.Join(t.TempDir(), "checkpoints")
	f.e.config.PatchStore = assistpatch.NewCheckpoints(dir)
	rec := assistpatch.Recovery{Manifest: s.Manifest(r.ID, f.binding.Revision.Commit, f.binding.Workflow.UID, "uid-a"), Files: s.Overlay}
	if err := f.e.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), rec); err != nil {
		t.Fatal(err)
	}
	return f, dir
}

func TestEndedCheckpointKeepsDayAfterNativeCollection(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, gone := range []bool{false, true} {
			t.Run(string(status)+map[bool]string{false: "/present", true: "/gone"}[gone], func(t *testing.T) { checkEndedCheckpointDay(t, status, gone) })
		}
	}
}

func checkEndedCheckpointDay(t *testing.T, status stepmodel.RunStatus, gone bool, reason ...string) {
	t.Helper()
	f, dir, timer, w := endedCheckpoint(t, status)
	if len(reason) > 0 {
		r, err := f.runs.Run(t.Context(), f.binding.RunID)
		if err != nil {
			t.Fatal(err)
		}
		r.DisplayReason = reason[0]
		f.runs.SeedRun(r)
	}
	native := checkpointWorkflow{object: w}
	if gone {
		native.object = nil
		native.err = apierrors.NewNotFound(schema.GroupResource{Resource: "workflows"}, w.Name)
	}
	f.e.config.Workflows = native
	tr := &tracking{binding: f.binding, lost: gone}
	if gone {
		f.e.observationSucceeded(t.Context(), tr)
	} else if err := f.e.settleArchive(t.Context(), tr, w); err != nil || !tr.settled {
		t.Fatal("archive did not settle", err)
	}
	assertCheckpointFiles(t, dir, 1, "collection removed durable checkpoint")
	if err := f.e.sweepCheckpoints(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertCheckpointFiles(t, dir, 1, "sweep removed unexpired checkpoint")
	config := f.e.config
	config.PatchStore = assistpatch.NewCheckpoints(dir)
	config.Pods = nil // Only the persisted checkpoint may supply terminal bytes.
	f.e = newTestExecutor(t, config)
	timer.Step(23*time.Hour + 59*time.Minute)
	assertEndedPatchReadable(t, f)
	timer.Step(time.Minute)
	denied, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err == nil || denied.Patch != "" || len(denied.Metadata.Files) != 0 {
		t.Fatal("expired cached checkpoint disclosed", denied, err)
	}
	timer.Step(time.Nanosecond)
	assertEndedCheckpointSwept(t, f, dir)
}

func assertEndedPatchReadable(t *testing.T, f *patchFixture) {
	t.Helper()
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(got.Patch, "+durable fix\n") {
		t.Fatal("retained terminal checkpoint unavailable", got, err)
	}
}

func TestEndedCheckpointRefusesForeignNativeAndSecrets(t *testing.T) {
	for _, mode := range []string{"replaced", "relabeled", "read-error", "secret", "purged"} {
		t.Run(mode, func(t *testing.T) {
			f, dir, _, w := endedCheckpoint(t, stepmodel.RunPassed)
			f.e.config.Workflows = checkpointWorkflow{object: w}
			assertEndedPatchReadable(t, f) // Exercise a cached candidate as well as disk recovery.
			switch mode {
			case "replaced":
				w.UID = "replacement"
			case "relabeled":
				w.Labels[nativebinding.RunLabel] = "successor"
			case "read-error":
				f.e.config.Workflows = checkpointWorkflow{err: context.DeadlineExceeded}
			case "secret":
				f.e.config.Workflows = checkpointStartupNative("absent")
				f.e.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) { return [][]byte{[]byte("durable fix")}, nil }
			case "purged":
				f.e.config.Runs = periodicCheckpointRuns{checkpointRuns: f.runs, read: func(context.Context, string) (stateport.Run, error) {
					return stateport.Run{}, publicerr.New(publicerr.NotFound, "Run is absent", "Inspect the Workflow.", nil)
				}}
			}
			got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{Limit: 1})
			if err == nil || got.Patch != "" || len(got.Metadata.Files) != 0 {
				t.Fatal("terminal disclosure check bypassed", mode, got, err)
			}
			if mode == "purged" {
				assertEndedCheckpointSwept(t, f, dir)
			}
		})
	}
}

func assertEndedCheckpointSwept(t *testing.T, f *patchFixture, dir string) {
	t.Helper()
	if err := f.e.sweepCheckpoints(t.Context()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("checkpoint retained after retirement", entries, err)
	}
}

func assertCheckpointFiles(t *testing.T, dir string, count int, reason string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != count {
		t.Fatal(reason, entries, err)
	}
}

func TestUnclaimedCheckpointStillRequiresOwnedNative(t *testing.T) {
	f, _, _, w := endedCheckpoint(t, stepmodel.RunPassed)
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Assistance.Count = 0 // A reserved fold need not have dispatched a resume.
	f.runs.SeedRun(r)
	f.e.config.Workflows = checkpointWorkflow{object: w}
	assertEndedPatchReadable(t, f)
	w.UID = "replacement"
	got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err == nil || got.Patch != "" || len(got.Metadata.Files) != 0 {
		t.Fatal("unclaimed patch bypassed native ownership", got, err)
	}
}

func TestDeletedBranchKeepsSavedPatchThroughCancellationRetention(t *testing.T) {
	for _, gone := range []bool{false, true} {
		checkEndedCheckpointDay(t, stepmodel.RunCancelled, gone, stateport.ReasonBranchDeleted)
	}
}
