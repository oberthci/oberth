package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"k8s.io/utils/clock"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestResumeInstantExitUsesDurableResult(t *testing.T) {
	for _, code := range []int{0, 7} {
		t.Run(fmt.Sprint(code), func(t *testing.T) { checkInstantExitDispatch(t, code) })
	}
}

func checkInstantExitDispatch(t *testing.T, code int) {
	t.Helper()
	f := liveResume(t)
	transport := f.pods.ExecFunc
	finished := false
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if finished {
			return errors.New(`container not found ("main")`)
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		f.dispatches++
		if err := finishInstantDispatch(t, f, ctx, code); err != nil {
			return err
		}
		finished = true
		return errors.New("exec reply lost after exit")
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		if err := e.HoldResume(t.Context(), f.request); err != nil {
			t.Fatal("recorded rerun was not accepted", err)
		}
	})
	if !finished || f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("recovery replayed or replaced the attempt", finished, f.dispatches, f.writes, f.pods.Deletes)
	}
}

func finishInstantDispatch(t *testing.T, f *liveResumeFixture, ctx context.Context, code int) error {
	t.Helper()
	// Complete the command and retain its receipt before the exec
	// transport can acknowledge that it started.
	command := exec.CommandContext(ctx, "sh", "-c", fmt.Sprintf("exit %d", code))
	_ = command.Run()
	if command.ProcessState == nil || command.ProcessState.ExitCode() != code {
		t.Fatal("instant command did not finish", command.ProcessState)
	}
	current, err := f.config.Runs.Run(ctx, f.request.Binding.RunID)
	if err != nil {
		return err
	}
	h := f.request.Hold
	outcome := "passed"
	if code != 0 {
		outcome = "failed"
	}
	return f.config.Runs.Assist(ctx, stateport.Action{Actor: "native"}, stateport.HoldAction{RunID: current.ID, Revision: current.Revision, NodeID: h.NodeID, PodUID: h.PodUID, Step: h.Step, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "finish", NativeUID: f.request.Binding.Workflow.UID, Generation: h.Generation, Outcome: outcome, Exit: new(code)}})
}

func TestResumeRecoveryRequiresMatchingFinalRecord(t *testing.T) {
	for _, change := range []string{"missing", "open inspection exit", "no exit", "no finish", "wrong workflow", "wrong node", "wrong pod", "wrong generation", "wrong operation", "passed nonzero", "failed zero", "expired", "abandoned", "unknown", "lost", "canceled", "read failure"} {
		t.Run(change, func(t *testing.T) { checkResumeRecoveryRecord(t, change) })
	}
}

func checkResumeRecoveryRecord(t *testing.T, change string) {
	t.Helper()
	f := liveResume(t)
	owner := f.config.Runs.(*statefake.Runs)
	reads := &dispatchRecordReads{dispatchRecordRuns: owner}
	f.config.Runs = reads
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if reads.dispatched {
			return errors.New("container already exited")
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		f.dispatches++
		current, err := owner.Run(ctx, f.request.Binding.RunID)
		if err != nil {
			return err
		}
		mutateDispatchRecord(&current, change)
		owner.SeedRun(current)
		reads.dispatched, reads.fail = true, change == "read failure"
		return errors.New("lost exec reply")
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		err := e.HoldResume(t.Context(), f.request)
		if err == nil || publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" {
			t.Fatal("unproven dispatch was acknowledged", err)
		}
	})
	if f.dispatches != 1 || reads.afterDispatch < 1 {
		t.Fatal("recovery replayed or skipped durable lookup", f.dispatches, reads.afterDispatch)
	}
}

func mutateDispatchRecord(r *stateport.Run, change string) {
	c := &r.Assistance.Cycles[0]
	c.Outcome, c.Exit, c.FinishedAt = "passed", new(0), new(c.StartedAt)
	switch change {
	case "missing":
		r.Assistance.Cycles = nil
	case "open inspection exit":
		c.Outcome, c.FinishedAt = "open", nil
	case "no exit":
		c.Exit = nil
	case "no finish":
		c.FinishedAt = nil
	case "passed nonzero":
		c.Exit = new(7)
	case "failed zero":
		c.Outcome = "failed"
	case "expired", "abandoned", "unknown", "lost", "canceled":
		c.Outcome = change
	default:
		mutateDispatchIdentity(c, change)
	}
}

func mutateDispatchIdentity(c *model.AssistCycle, change string) {
	switch change {
	case "wrong workflow":
		c.NativeUID = "another-workflow"
	case "wrong node":
		c.NodeID = "another-node"
	case "wrong pod":
		c.PodUID = "replacement"
	case "wrong generation":
		c.Generation++
	case "wrong operation":
		c.Sequence++
	}
}

type dispatchRecordRuns = argojob.Runs

type dispatchRecordReads struct {
	dispatchRecordRuns
	dispatched, fail bool
	afterDispatch    int
}

func (r *dispatchRecordReads) AssistCycle(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, error) {
	if r.dispatched {
		r.afterDispatch++
		if r.fail {
			return model.AssistCycle{}, errors.New("durable record unavailable")
		}
	}
	return r.dispatchRecordRuns.AssistCycle(ctx, q)
}

func TestResumeLiveReplyDoesNotReadRecoveryRecord(t *testing.T) {
	f := liveResume(t)
	reads := &dispatchRecordReads{dispatchRecordRuns: f.config.Runs}
	f.config.Runs = reads
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			reads.dispatched, reads.fail = true, true
		}
		return transport(ctx, q)
	}
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	if reads.afterDispatch != 0 || f.dispatches != 1 {
		t.Fatal("acknowledged dispatch consulted recovery", reads.afterDispatch, f.dispatches)
	}
}

func TestResumeRecoveryDurableLookupAfterHelperDeadline(t *testing.T) {
	for _, outcome := range []string{"unknown", "completed", "blocked lookup"} {
		t.Run(outcome, func(t *testing.T) { checkExpiredHelperRecord(t, outcome) })
	}
}

func checkExpiredHelperRecord(t *testing.T, outcome string) {
	t.Helper()
	f := liveResume(t)
	reads := &expiredHelperRecordRuns{dispatchRecordRuns: f.config.Runs, outcome: outcome}
	f.config.Runs = reads
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if reads.dispatched {
			<-ctx.Done()
			return ctx.Err()
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		f.dispatches++
		reads.dispatched = true
		return errors.New("exec reply lost")
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		start := (clock.RealClock{}).Now()
		err := e.HoldResume(ctx, f.request)
		elapsed := (clock.RealClock{}).Now().Sub(start)
		checkExpiredHelperResult(t, outcome, err)
		want := 3 * time.Second
		if outcome == "blocked lookup" {
			want += 500 * time.Millisecond
		}
		if elapsed != want || ctx.Err() != nil || reads.reads != 1 || !reads.live {
			t.Error("record lookup lost its own bounded live context", elapsed, ctx.Err(), reads.reads, reads.live)
		}
	})
	if f.dispatches != 1 || f.writes != 1 {
		t.Fatal("dispatch replayed", f.dispatches, f.writes)
	}
}

func checkExpiredHelperResult(t *testing.T, outcome string, err error) {
	t.Helper()
	if outcome == "completed" {
		if err != nil {
			t.Error("durable receipt lost after helper timeout", err)
		}
	} else if publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" {
		t.Error(err)
	}
}

type expiredHelperRecordRuns struct {
	dispatchRecordRuns
	outcome          string
	dispatched, live bool
	reads            int
}

func (r *expiredHelperRecordRuns) AssistCycle(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, error) {
	if !r.dispatched {
		return r.dispatchRecordRuns.AssistCycle(ctx, q)
	}
	r.reads++
	r.live = ctx.Err() == nil
	if err := ctx.Err(); err != nil {
		return model.AssistCycle{}, err
	}
	if r.outcome == "blocked lookup" {
		<-ctx.Done()
		return model.AssistCycle{}, ctx.Err()
	}
	cycle, err := r.dispatchRecordRuns.AssistCycle(ctx, q)
	if r.outcome == "completed" {
		cycle.Outcome, cycle.Exit, cycle.FinishedAt = "passed", new(0), new(cycle.StartedAt)
	}
	return cycle, err
}
