package argojob_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestPatchOnlySealedRetryBindsSubmission(t *testing.T) {
	for _, failure := range []string{"before dispatch", "lost checkpoint reply"} {
		for _, retry := range []string{"changed", "same", "omitted"} {
			t.Run(failure+"/"+retry, func(t *testing.T) {
				checkPatchOnlySealedRetry(t, failure, retry)
			})
		}
	}
}

func checkPatchOnlySealedRetry(t *testing.T, failure, retry string) {
	t.Helper()
	f, _ := patchNative(t)
	f.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[0].HoldPatchOnly = "shared storage"
	runs.SeedRun(r)
	transport := &submittedPatchTransport{f: f}
	f.pods.ExecFunc = transport.exec
	original := "diff --git a/review.txt b/review.txt\nnew file mode 100644\n--- /dev/null\n+++ b/review.txt\n@@ -0,0 +1 @@\n+first revision\n"
	f.request.Patch = original
	if failure == "before dispatch" {
		f.request.BeforeDispatch = func(context.Context) error { return errors.New("dispatch audit unavailable") }
	} else {
		f.config.Runs = &lostSubmittedCheckpointReply{submittedCheckpointRuns: runs}
	}
	native := newTestExecutor(t, f.config)
	firstErr := native.HoldResume(t.Context(), f.request)
	if firstErr == nil || f.dispatches != 0 {
		t.Fatal("fixture did not stop before dispatch", firstErr, f.dispatches)
	}
	before, err := runs.Run(t.Context(), r.ID)
	compositionOK(t, err)
	if before.Assistance.Patch.State != "sealed" {
		t.Fatal("fixture did not seal source", firstErr)
	}
	f.request.BeforeDispatch = f.dispatchCycle
	switch retry {
	case "changed":
		f.request.Patch = strings.ReplaceAll(original, "first revision", "second revision")
	case "omitted":
		f.request.Patch = ""
	}
	// Recover through a fresh executor, including the durable checkpoint preimage.
	err = newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	if retry == "changed" {
		checkPatchOnlyChangedRetry(t, f, before, err)
		return
	}
	if err != nil || f.dispatches != 1 || string(transport.capture.Changes["review.txt"].File.Data) != "first revision\n" {
		t.Fatal("idempotent sealed recovery failed", err, f.dispatches)
	}
}

func checkPatchOnlyChangedRetry(t *testing.T, f *liveResumeFixture, before stateport.Run, err error) {
	t.Helper()
	after, readErr := f.config.Runs.Run(t.Context(), before.ID)
	compositionOK(t, readErr)
	if err == nil || f.dispatches != 0 || publicerr.Classify(err).Reason() != "sealed source changed" {
		t.Fatal("changed submission silently reused sealed source", err, f.dispatches)
	}
	if !reflect.DeepEqual(before.Assistance, after.Assistance) {
		t.Fatal("refusal changed sealed assistance")
	}
}

type submittedCheckpointRuns = argojob.Runs

type lostSubmittedCheckpointReply struct {
	submittedCheckpointRuns
	lost bool
}

func (s *lostSubmittedCheckpointReply) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	err := s.submittedCheckpointRuns.Assist(ctx, a, q)
	if err == nil && !s.lost && q.Cycle != nil && q.Cycle.Operation == "checkpoint" && q.Cycle.Patch != nil && q.Cycle.Patch.State == "sealed" {
		s.lost = true
		return errors.New("checkpoint saved; reply lost")
	}
	return err
}
