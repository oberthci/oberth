package argojob

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// Exercise the review reproduction through HoldResume and the real helper.
func TestReviewExecPatchSealedRetry(t *testing.T) {
	for _, independent := range []bool{false, true} {
		name := map[bool]string{false: "patch_alone", true: "patch_and_independent_edit"}[independent]
		for _, failure := range []string{"before dispatch", "lost checkpoint reply"} {
			for _, retry := range []string{"same", "omitted", "changed", "changed source"} {
				t.Run(name+"/"+failure+"/"+retry, func(t *testing.T) {
					checkExecPatchSealedRetry(t, independent, failure, retry)
				})
			}
		}
	}
}

func execPatchRetryFixture(t *testing.T) (*patchFixture, HoldResumeRequest, string) {
	t.Helper()
	f := newPatchFixture(t)
	f.binding.RepositoryID, f.binding.Ref, f.binding.Trigger = 1, "refs/heads/work", "branch"
	f.binding.Identity = sourcecontract.Digest([]byte("pipeline admission"))
	f.binding.SpecSHA256 = sourcecontract.Digest([]byte("pipeline spec"))
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	_, r.Admission.Plan, _ = upstreamGraph()
	f.runs.SeedRun(r)
	h, root := f.hold(t, "test", f.base, nil)
	q, _ := preparePipelineResume(t, f, h)
	q.FromStep, q.Patch = "", recoveryPatch
	return f, q, root
}

func checkExecPatchSealedRetry(t *testing.T, independent bool, failure, retry string) {
	t.Helper()
	f, q, root := execPatchRetryFixture(t)
	if independent {
		writeRetrySource(t, root, "b", "local edit\n")
	}
	if failure == "before dispatch" {
		q.BeforeDispatch = func(context.Context) error { return errors.New("dispatch audit unavailable") }
	} else {
		f.e.config.Runs = &lostExecCheckpointReply{checkpointRuns: f.runs}
	}
	o := f.pods.owners[q.Hold.PodName]
	before := sealExecPatchBeforeDispatch(t, f, q)
	q.BeforeDispatch = func(context.Context) error { return nil }
	switch retry {
	case "omitted":
		q.Patch = ""
	case "changed":
		q.Patch = strings.ReplaceAll(recoveryPatch, "+fixed", "+different")
	case "changed source":
		writeRetrySource(t, root, "b", "changed after sealing\n")
	}
	// Recreate the executor so only the checkpoint and helper retain state.
	err := newTestExecutor(t, f.e.config).HoldResume(t.Context(), q)
	if retry == "changed" || retry == "changed source" {
		checkExecPatchRetryRefusal(t, f, before, err)
		return
	}
	if err != nil || len(o.dispatch) != 1 {
		t.Fatal("identical or omitted retry failed to dispatch exactly once", err, len(o.dispatch))
	}
	files := map[string]string{"a": "fixed\n", "b": "C b\n"}
	if independent {
		files["b"] = "local edit\n"
	}
	checkSubmittedFiles(t, root, files)
}

func sealExecPatchBeforeDispatch(t *testing.T, f *patchFixture, q HoldResumeRequest) stateport.Run {
	t.Helper()
	o := f.pods.owners[q.Hold.PodName]
	firstErr := f.e.HoldResume(t.Context(), q)
	before, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil || firstErr == nil || before.Assistance.Patch.State != "sealed" || len(o.dispatch) != 0 {
		t.Fatal("fixture did not seal before dispatch failure", firstErr, err, before.Assistance)
	}
	return before
}

func checkExecPatchRetryRefusal(t *testing.T, f *patchFixture, before stateport.Run, err error) {
	t.Helper()
	o := f.pods.owners["test"]
	after, readErr := f.runs.Run(t.Context(), f.binding.RunID)
	if readErr != nil || err == nil || publicerr.Classify(err).Reason() != "sealed source changed" || len(o.dispatch) != 0 || !reflect.DeepEqual(before.Assistance, after.Assistance) {
		t.Fatal("changed retry bypassed sealed identity", err, readErr, len(o.dispatch))
	}
}

func writeRetrySource(t *testing.T, root, path, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

type lostExecCheckpointReply struct {
	checkpointRuns
	lost bool
}

func (s *lostExecCheckpointReply) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	err := s.checkpointRuns.Assist(ctx, a, q)
	if err == nil && !s.lost && q.Cycle != nil && q.Cycle.Operation == "checkpoint" && q.Cycle.Patch != nil && q.Cycle.Patch.State == "sealed" {
		s.lost = true
		return errors.New("checkpoint saved; reply lost")
	}
	return err
}
