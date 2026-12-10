package service_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func resumeLive(t *testing.T, f *fixture, h model.LiveHold) (apicontract.ResumeResult, error) {
	t.Helper()
	call, err := f.s.PrepareRunResume(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunResumeArgs{ID: h.RunID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	if err != nil {
		return apicontract.ResumeResult{}, err
	}
	return call(t.Context())
}
func TestSameRunThreeFixes(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	calls := 0
	f.holds.ResumeFunc = func(ctx context.Context, r stateport.Run, selected model.LiveHold, q service.HoldResumption) error {
		operation, err := acceptHeldDispatch(ctx, q)
		if err != nil {
			return err
		}
		calls++
		f.checkCycleBeforeDispatch(ctx, t, selected, operation)
		h.Results = append(h.Results, model.HoldResult{Generation: h.Generation, OperationID: operation, Outcome: "failed", ExitCode: 7})
		h.Generation++
		f.holds.setLive(runID, []model.LiveHold{h})
		return nil
	}
	for generation := int64(1); generation <= 3; generation++ {
		h.Generation = generation
		out, err := resumeLive(t, f, h)
		if err != nil || out.Run != runID || out.Cycle != generation {
			t.Fatal("same-run fix failed", out, err)
		}
	}
	if err := f.s.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	checkThreeCycleResults(t, f, h, calls)
}
func TestSameRunTwoHeldSteps(t *testing.T) {
	f := heldFixture(t)
	r, _ := f.store.Run(t.Context(), runID)
	// Both held steps remain independently selectable in the same run.
	first, second := fixtureHold(runID), fixtureHold(runID)
	first.Step = "build"
	second.Step = "test"
	second.NodeID = "second"
	second.PodUID = "second-pod"
	second.PodName = "second-pod"
	r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: "test", Name: "test", HoldEligible: true, HoldArmed: true})
	f.store.native.SeedRun(r)
	f.holds.setLive(runID, []model.LiveHold{first, second})
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	for _, h := range []model.LiveHold{second, first} {
		out, err := resumeLive(t, f, h)
		if err != nil || out.Run != runID {
			t.Fatal(out, err)
		}
	}
	r, _ = f.store.Run(t.Context(), runID)
	if r.Assistance.Count != 2 || len(r.Assistance.Steps) != 2 || r.Assistance.Cycles[0].NodeID != second.NodeID || r.Assistance.Cycles[1].NodeID != first.NodeID {
		t.Fatal("held siblings lost independent cycles", r.Assistance)
	}
}
func TestLiveResumeRefusesCommit(t *testing.T) {
	f := heldFixture(t)
	f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
		t.Fatal("live commit dispatched")
		return nil
	}
	before, _ := f.store.Run(t.Context(), runID)
	call, err := f.s.PrepareRunResume(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: fixtureHold(runID).PodUID, HoldGeneration: 1, Commit: head})
	if err == nil {
		_, err = call(t.Context())
	}
	after, _ := f.store.Run(t.Context(), runID)
	if err == nil || after.Assistance.Count != 0 || after.Revision != before.Revision {
		t.Fatal("live commit was accepted or counted", err, after)
	}
}
func TestAssistRestartUnknownDispatch(t *testing.T) {
	f := heldFixture(t)
	attempts := 0
	unknown := errors.New("reply unavailable")
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := acceptHeldDispatch(ctx, q); err != nil {
			return err
		}
		attempts++
		return unknown
	}
	h := fixtureHold(runID)
	if _, err := resumeLive(t, f, h); !errors.Is(err, unknown) {
		t.Fatal(err)
	}
	r, _ := f.store.Run(t.Context(), runID)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Cause != "dispatch_unknown" {
		t.Fatal("unknown dispatch lost its intent", r.Assistance)
	}
	f.restart(t)
	h.Generation = 2
	h.State = "held"
	h.Results = []model.HoldResult{{Generation: 1, OperationID: "cycle-1", Outcome: "failed", ExitCode: 7}}
	if err := f.s.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, _ = f.store.Run(t.Context(), runID)
	if attempts != 1 || r.Assistance.Count != 1 || r.Assistance.Cycles[0].Outcome != "failed" {
		t.Fatal("restart replayed or lost exact result", attempts, r.Assistance)
	}
}
func TestAssistGenerationNotices(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	for generation := int64(1); generation <= 3; generation++ {
		h.Generation = generation
		if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
		if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.store.Events(t.Context(), stateport.EventFilter{Kinds: []model.EventKind{model.EventRunHeld}, Limit: 100})
	if err != nil || len(page.Events) != 3 {
		t.Fatal("generations shared a notice key", page, err)
	}
}
func TestAssistResumeAuditFailurePreventsDispatch(t *testing.T) {
	f := heldFixture(t)
	dispatched := false
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := acceptHeldDispatch(ctx, q); err != nil {
			return err
		}
		dispatched = true
		return nil
	}
	failure := errors.New("audit unavailable")
	f.store.WriteError = failure
	if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if dispatched {
		t.Fatal("resume dispatched before audit")
	}
}

func TestAssistGenerationWaitContinuation(t *testing.T) {
	f, _, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	one := observationPayload[apicontract.WaitResult](t, readObservation(t, f, first.TaskID))
	if len(one.HeldNotices) != 1 || one.HeldNotices[0].Generation != 1 {
		t.Fatal(one)
	}
	h.Generation = 2
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: first.TaskID})
	two := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID))
	if len(two.HeldNotices) != 1 || two.HeldNotices[0].Generation != 2 {
		t.Fatal("wait deduped the next generation", two)
	}
}

func (f *fixture) checkCycleBeforeDispatch(ctx context.Context, t *testing.T, h model.LiveHold, operation string) {
	t.Helper()
	current, err := f.store.Run(ctx, h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !current.Origin.Assisted || current.Assistance.Count != h.Generation || operation != fmt.Sprintf("cycle-%d", h.Generation) || current.ID != runID {
		t.Fatal("native dispatch preceded cycle, audit or taint", current, operation)
	}
}
func checkThreeCycleResults(t *testing.T, f *fixture, h model.LiveHold, calls int) {
	t.Helper()
	current, err := f.store.Run(t.Context(), runID)
	if err != nil || current.Assistance.Count != 3 || calls != 3 {
		t.Fatal("fixes lost same-run count", current.Assistance, err, calls)
	}
	for _, cycle := range current.Assistance.Cycles {
		if cycle.Outcome != "failed" || cycle.PodUID != h.PodUID {
			t.Fatal("helper result did not close exact generation", cycle)
		}
	}
}

func TestAssistPodLossClosesCycle(t *testing.T) {
	f := heldFixture(t)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	h := fixtureHold(runID)
	if _, err := resumeLive(t, f, h); err != nil {
		t.Fatal(err)
	}
	h.State, h.PodUID = "lost", ""
	if err := f.s.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 1 || r.Assistance.Cycles[0].Outcome != "lost" {
		t.Fatal("Pod loss left a live cycle", r.Assistance, err)
	}
}

func TestAssistExecAndResumeShareCycle(t *testing.T) {
	f := heldFixture(t)
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		return apicontract.ExecResult{ExitCode: 7}, nil
	}
	before := countedExecCycle(t, f)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	out, err := resumeLive(t, f, fixtureHold(runID))
	if err != nil || out.Cycle != 1 {
		t.Fatal("resume did not join the exec cycle", out, err)
	}
	after, _ := f.store.Run(t.Context(), runID)
	if after.Assistance.Count != 1 || after.Assistance.Cycles[0].Actor != before.Assistance.Cycles[0].Actor {
		t.Fatal("resume replaced the cycle or opening actor", after.Assistance)
	}
}

func countedExecCycle(t *testing.T, f *fixture) stateport.Run {
	t.Helper()
	for range 2 {
		call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "build", Argv: []string{"diagnose"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = call(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	before, err := f.store.Run(t.Context(), runID)
	if err != nil || before.Assistance.Count != 1 || !before.Origin.Assisted || before.Assistance.Cycles[0].Cause != "exec_failed" {
		t.Fatal("exec did not use one counted cycle", before.Assistance, err)
	}
	return before
}

func TestAssistResumeRootHold(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries[0].Path = ""
	f.store.native.SeedRun(r)
	h := fixtureHold(runID)
	h.Step, h.State = "", "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	list, err := f.s.PrepareRunHoldList(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := list(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	dispatched := false
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, selected model.LiveHold, q service.HoldResumption) error {
		if selected.Step != "" {
			t.Fatal("root identity changed", selected)
		}
		_, err := acceptHeldDispatch(ctx, q)
		dispatched = err == nil
		return err
	}
	out, err := resumeLive(t, f, page.Holds[0])
	if err != nil || !dispatched || out.Run != runID || out.Cycle != 1 {
		t.Fatal("listed root hold cannot resume", out, dispatched, err)
	}
}
func TestAssistAbandonInFlightCycleIsImmutable(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := acceptHeldDispatch(ctx, q); err != nil {
			return err
		}
		call, err := f.s.PrepareRunHoldAbandon(ctx, apicontract.Caller{Actor: caller()}, apicontract.RunHoldAbandonArgs{Category: "outside-container", ID: runID, Step: h.Step})
		if err != nil {
			return err
		}
		_, err = call(ctx)
		return err
	}
	if _, err := resumeLive(t, f, h); err != nil {
		t.Fatal(err)
	}
	before, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: "failed", ExitCode: 137}}
	h.State = "failed"
	if err = f.s.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	after, err := f.store.Run(t.Context(), runID)
	if err != nil || after.Assistance.Cycles[0].Outcome != "abandoned" || after.Revision != before.Revision {
		t.Fatal("late authored result replaced abandoned outcome", after.Assistance, err)
	}
}

func TestAssistPatchBlockIsNotUnknownDispatch(t *testing.T) {
	f := heldFixture(t)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, h model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		r, err := f.store.Run(ctx, h.RunID)
		if err != nil {
			return err
		}
		err = f.store.Assist(ctx, stateport.Action{Actor: caller().Identity}, stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation, Operation: "checkpoint", Cause: "patch_blocked", Patch: &model.AssistPatch{State: "blocked"}}})
		if err != nil {
			return err
		}
		return assistpatch.Refuse("patch includes binary files")
	}
	if _, err := resumeLive(t, f, fixtureHold(runID)); err == nil {
		t.Fatal("blocked export accepted")
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 0 || r.Assistance.Cycles[0].Cause != "patch_blocked" {
		t.Fatal("blocked collection reported a dispatch", r.Assistance, err)
	}
}

func TestPatchOnlyResumePassesSubmission(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	patch := "diff --git a/test b/test\n--- a/test\n+++ b/test\n@@ -1 +1 @@\n-fail\n+pass\n"
	seen := false
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, selected model.LiveHold, q service.HoldResumption) error {
		if q.Patch != patch || selected.PodUID != h.PodUID {
			t.Fatal("submission lost across service boundary", q.Patch, selected)
		}
		seen = true
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	call, err := f.s.PrepareRunResume(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Patch: patch})
	if err == nil {
		_, err = call(t.Context())
	}
	if err != nil || !seen {
		t.Fatal(err, seen)
	}
}

func TestPatchOnlyDiffRefusedForTerminalResume(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
	f.store.native.SeedRun(r)
	f.c.Git = resumeGit{f.c.Git, true}
	spy := &resumeStarterSpy{Starter: f.c.Starter}
	f.c.Starter = spy
	f.restart(t)
	call, err := f.s.PrepareRunResume(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunResumeArgs{ID: r.ID, Commit: head, Patch: "diff"})
	if err == nil {
		_, err = call(t.Context())
	}
	if err == nil || spy.calls != 0 {
		t.Fatal("terminal retry accepted live source diff", err, spy.calls)
	}
}
