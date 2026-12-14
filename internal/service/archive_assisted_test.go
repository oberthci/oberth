package service_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestEndedInterventionArchivesThroughService(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"exec-only", "exec-resume-passed", "capture-failed", "abandoned", "expired-after-exec", "cancelled-held", "restart-before-finish", "old-stuck-row"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			archiveEndedIntervention(t, mode)
		})
	}
}

func archiveEndedIntervention(t *testing.T, mode string) {
	t.Helper()
	f, db, path, h := newArchiveIntervention(t)
	status := archiveInterventionOutcome(t, f, h, mode)
	if mode == "restart-before-finish" {
		db = restartArchiveStore(t, f, db, path)
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: status, Reason: string(status)}); err != nil {
		t.Fatal(err)
	}
	if mode == "old-stuck-row" {
		db = restartArchiveStore(t, f, db, path)
	}
	r := endedArchiveRow(t, db, mode)
	assertInterventionHandoff(t, db, r)
	assertInterventionRetention(t, db)
}

func newArchiveIntervention(t *testing.T) (*fixture, *store.Store, string, model.LiveHold) {
	t.Helper()
	f, db, path, _ := realNoticeFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	bindDeadlineRun(t, db, r)
	h := fixtureHold(runID)
	f.holds.setLive(runID, []model.LiveHold{h})
	step := stepmodel.RunStep{Path: h.Step, Name: h.Step, Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}
	if err := db.SaveProgress(t.Context(), runID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: h.Step, Argv: []string{"true"}})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	return f, db, path, h
}

func endedArchiveRow(t *testing.T, db *store.Store, mode string) stateport.Run {
	t.Helper()
	r, err := db.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 1 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome == "open" {
		t.Fatal("intervention did not finish durably", r.Assistance, err)
	}
	if mode == "capture-failed" && r.Assistance.Patch.State != "sealed" {
		t.Fatal("captured patch was not retained", r.Assistance.Patch)
	}
	archive, err := db.ArchiveState(t.Context(), runID)
	if err != nil || archive.Handoff != nil {
		t.Fatal("fixture did not retain an unarchived row", archive, err)
	}
	obligations, err := db.Obligations(t.Context(), runID)
	wantObligations := 0
	if mode == "cancelled-held" {
		wantObligations = 1
	}
	if err != nil || len(obligations) != wantObligations {
		t.Fatal("unexpected durable work", obligations, err)
	}
	return r
}

func assertInterventionHandoff(t *testing.T, db *store.Store, r stateport.Run) {
	t.Helper()
	generation, err := db.ReopenArchive(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	proof := logcontract.ArchiveProof{Version: logcontract.ArchiveVersion, Generation: generation, WorkflowUID: r.Origin.NativeUID(), Digest: strings.Repeat("a", 64), Body: logcontract.ArchiveFile{Present: true}, Index: logcontract.ArchiveFile{Present: true}}
	if err := db.CommitArchive(t.Context(), runID, proof); err != nil {
		t.Fatal("closed intervention blocks archive handoff", err)
	}
	archive, err := db.ArchiveState(t.Context(), runID)
	if err != nil || archive.Handoff == nil || *archive.Handoff != proof {
		t.Fatal("archive handoff not durable", archive, err)
	}
	after, err := db.Run(t.Context(), runID)
	if err != nil || !reflect.DeepEqual(r, after) {
		t.Fatal("handoff changed verdict or assistance history", after, err)
	}
}

func assertInterventionRetention(t *testing.T, db *store.Store) {
	t.Helper()
	reason, err := db.LogProtection(t.Context(), runID)
	if err != nil || reason != "inspection protects logs" {
		t.Fatal("handoff widened retention policy", reason, err)
	}
	if err = db.BeginPurge(t.Context(), stateport.Action{Actor: caller().Identity}, runID, "purge"); err == nil {
		t.Fatal("handoff authorized destructive purge")
	}
}

func restartArchiveStore(t *testing.T, f *fixture, db *store.Store, path string) *store.Store {
	t.Helper()
	if err := f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return reopenNoticeStore(t, f, path)
}

func archiveInterventionOutcome(t *testing.T, f *fixture, h model.LiveHold, mode string) stepmodel.RunStatus {
	t.Helper()
	switch mode {
	case "exec-resume-passed", "capture-failed":
		return resumeArchiveIntervention(t, f, h, mode)
	case "abandoned":
		call, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{ID: runID, Step: h.Step, Category: "outside-container"})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	case "expired-after-exec":
		h.State = "expired"
		if err := f.s.ReconcileHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	case "cancelled-held":
		if _, err := f.s.Cancel(t.Context(), caller(), actionInput{ID: runID}); err != nil {
			t.Fatal(err)
		}
		return stepmodel.RunCancelled
	}
	return stepmodel.RunFailed
}

func resumeArchiveIntervention(t *testing.T, f *fixture, h model.LiveHold, mode string) stepmodel.RunStatus {
	t.Helper()
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, h model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		if mode == "capture-failed" {
			if err := captureArchivePatch(ctx, f, h); err != nil {
				return err
			}
		}
		return q.BeforeDispatch(ctx)
	}
	if _, err := resumeLive(t, f, h); err != nil {
		t.Fatal(err)
	}
	h.State = "failed"
	h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: "failed", ExitCode: 7}}
	if mode == "exec-resume-passed" {
		h.State = "passed"
		h.Results[0].Outcome, h.Results[0].ExitCode = "passed", 0
	}
	if err := f.s.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if mode == "exec-resume-passed" {
		return stepmodel.RunPassed
	}
	return stepmodel.RunFailed
}

func captureArchivePatch(ctx context.Context, f *fixture, h model.LiveHold) error {
	r, err := f.c.Runs.Run(ctx, runID)
	if err != nil {
		return err
	}
	change := &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: r.Origin.NativeUID(), Generation: h.Generation, BeforeDigest: strings.Repeat("a", 64), AfterDigest: strings.Repeat("b", 64), Patch: &model.AssistPatch{State: "sealed", Digest: strings.Repeat("c", 64), Size: 12, Files: []string{"fix.txt"}}}
	return f.c.HoldStore.Assist(ctx, stateport.Action{Actor: caller().Identity}, stateport.HoldAction{RunID: runID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: change})
}
