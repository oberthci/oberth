package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestLiveResumeAuditsUnknownExitWithoutRefusing(t *testing.T) {
	for _, exit := range []int{0, -1, 256, 1, 137, 255} {
		t.Run(fmt.Sprint(exit), func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			h.OriginalExit = exit
			f.holds.setLive(runID, []model.LiveHold{h})
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
				_, err := acceptHeldDispatch(ctx, q)
				return err
			}
			if _, err := resumeLive(t, f, h); err != nil {
				t.Fatal("exit metadata blocked live resume", err)
			}
			checkResumeAuditExit(t, f, exit)
		})
	}
}

func TestAssistResumeNoteBoundedInAudit(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.OriginalExit = 1
	f.holds.setLive(runID, []model.LiveHold{h})
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	call, err := f.s.PrepareRunResume(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Note: "reviewed\n" + strings.Repeat("界", 250)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(t.Context()); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range f.store.native.Audits() {
		var a stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &a) == nil && a.Cycle != nil && a.Cycle.Operation == "resume" {
			found = true
			if len([]rune(a.Note)) != 200 || strings.ContainsAny(a.Note, "\r\n") {
				t.Fatal("unbounded operator note", a.Note)
			}
			if a.FailedExit == nil || *a.FailedExit != 1 {
				t.Fatal("held command exit not recorded before dispatch", a.FailedExit)
			}
		}
	}
	if !found {
		t.Fatal("note not recorded before dispatch")
	}
}

func TestAssistExecReceiptKeepsAuditDigest(t *testing.T) {
	f := heldFixture(t)
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		return apicontract.ExecResult{ExitCode: 7}, nil
	}
	argv := []string{"repair", "private-argument"}
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: argv, Reason: "repair"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(t.Context()); err != nil {
		t.Fatal(err)
	}
	expected := (stateport.HoldAction{Argv: argv}).Audit("").ArgvSHA256
	found := false
	for _, row := range f.store.native.Audits() {
		var a stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &a) == nil && a.Cycle != nil && a.Cycle.Operation == "checkpoint" {
			found = true
			if a.Cycle.ExecSHA256 != expected || a.Cycle.Exit == nil || *a.Cycle.Exit != 7 {
				t.Fatal("exec result lacks its redacted command identity", a)
			}
		}
	}
	if !found {
		t.Fatal("exec result was not recorded")
	}
}

func checkResumeAuditExit(t *testing.T, f *fixture, exit int) {
	t.Helper()
	found := false
	for _, row := range f.store.native.Audits() {
		var a stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &a) != nil || a.Cycle == nil || a.Cycle.Operation != "resume" {
			continue
		}
		found = true
		known := exit > 0 && exit <= 255
		if (a.FailedExit != nil) != known || known && *a.FailedExit != exit {
			t.Fatal("audit invented or lost the failed exit", exit, a.FailedExit)
		}
	}
	if !found {
		t.Fatal("resume lost its audit")
	}
}
