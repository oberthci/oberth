package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
)

func TestResumeInstantExitCLIAndMCP(t *testing.T) {
	t.Parallel()
	for _, transport := range []string{"CLI", "MCP"} {
		for _, code := range []int{0, 7} {
			t.Run(fmt.Sprintf("%s/exit%d", transport, code), func(t *testing.T) {
				checkInstantResumeTransport(t, transport, code)
			})
		}
	}
}

func checkInstantResumeTransport(t *testing.T, transport string, code int) {
	t.Helper()
	f := newHeldStatusFixture(t)
	checkpointTransport(t, &f.config)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal("missing observed hold", holds, err)
	}
	h := holds[0]
	checkDispatch := instantResumeTransport(t, f, h, code)
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	server := liveLogAPI(t, f.svc.Bindings())
	synctest.Test(t, func(t *testing.T) {
		var raw []byte
		if transport == "CLI" {
			words := []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json"}
			if status := app.run(t.Context(), words); status != 0 {
				t.Fatal("CLI lost completed rerun", status, out.String(), diagnostic.String())
			}
			raw = out.Bytes()
		} else {
			raw = heldStatusTool(t, server, "run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
		}
		var result apicontract.ResumeResult
		if err := json.Unmarshal(raw, &result); err != nil || result.Run != f.run.ID || result.Mode != "held" || result.Cycle != 1 {
			t.Fatal("resume lost accepted dispatch identity", string(raw), err)
		}
	})
	checkDispatch()
	checkInstantResumeRecord(t, f, code)
}

func instantResumeTransport(t *testing.T, f *heldStatusFixture, h model.LiveHold, code int) func() {
	t.Helper()
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	dispatches, closed := 0, false
	outcome := "passed"
	if code != 0 {
		outcome = "failed"
	}
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if closed {
			return errors.New(`container not found ("main")`)
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		dispatches++
		command := exec.CommandContext(ctx, "sh", "-c", fmt.Sprintf("exit %d", code))
		_ = command.Run()
		if command.ProcessState == nil || command.ProcessState.ExitCode() != code {
			return fmt.Errorf("instant command did not exit %d: %v", code, command.ProcessState)
		}
		id := ""
		for i, word := range q.Command {
			if word == "--operation-id" {
				id = q.Command[i+1]
			}
		}
		h.State, h.OriginalExit = outcome, code
		h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: id, Outcome: outcome, ExitCode: code}}
		if err := f.svc.ReconcileHold(ctx, h); err != nil {
			return err
		}
		closed = true
		return errors.New("exec reply lost after exit")
	}
	return func() {
		t.Helper()
		if dispatches != 1 || !closed || pods.Deletes != 0 {
			t.Fatal("dispatch was replayed or not recorded", dispatches, closed, pods.Deletes)
		}
	}
}

func checkInstantResumeRecord(t *testing.T, f *heldStatusFixture, code int) {
	t.Helper()
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || len(r.Assistance.Cycles) != 1 {
		t.Fatal("dispatch result was not recorded", r.Assistance, err)
	}
	outcome := "passed"
	if code != 0 {
		outcome = "failed"
	}
	c := r.Assistance.Cycles[0]
	if c.Outcome != outcome || c.Exit == nil || *c.Exit != code || c.Cause == "dispatch_unknown" {
		t.Fatal("resume overwrote the recorded result", c)
	}
}
