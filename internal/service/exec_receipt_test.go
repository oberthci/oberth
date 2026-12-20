package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIdenticalExecsKeepTheirOwnReceipts(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprint(lost), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { identicalExecReceipts(t, lost) })
		})
	}
}

func identicalExecReceipts(t *testing.T, lost bool) {
	t.Helper()
	f := heldFixture(t)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	count := 0
	failure := errors.New("reply lost")
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		count++
		if count == 1 {
			close(entered)
			<-release
			if lost {
				return apicontract.ExecResult{}, failure
			}
			return apicontract.ExecResult{ExitCode: 7}, nil
		}
		return apicontract.ExecResult{ExitCode: 0}, nil
	}
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"repair"}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, err := call(t.Context()); done <- err }()
	<-entered
	if _, err = call(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(release)
	var want error
	if lost {
		want = failure
	}
	if err = <-done; !errors.Is(err, want) {
		t.Fatal(err)
	}
	audits, ids := execAuditRows(t, f)
	if len(ids) != 2 || count != 2 {
		t.Fatal(ids, count)
	}
	banner := stateport.AssistBanner(model.AssistCycle{NodeID: "node", PodUID: "pod-uid", NativeUID: "workflow-uid", Generation: 1}, audits, "")
	first := "7"
	if lost {
		first = "unknown"
	}
	for i, exit := range []string{first, "0"} {
		if !strings.Contains(banner, fmt.Sprintf("audit %d] -> exit %s\n", ids[i], exit)) {
			t.Fatal("receipt assigned to another dispatch", banner)
		}
	}
}

func execAuditRows(t *testing.T, f *fixture) ([]stateport.HoldAudit, []int64) {
	t.Helper()
	var audits []stateport.HoldAudit
	var ids []int64
	for _, row := range f.store.native.Audits() {
		var a stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &a) != nil || a.Cycle == nil {
			continue
		}
		a.ID = row.ID
		audits = append(audits, a)
		if a.Cycle.Operation == "exec" {
			ids = append(ids, row.ID)
		}
	}
	return audits, ids
}

func TestKnownInspectionRefusalIsRecorded(t *testing.T) {
	for id, reason := range map[string]string{
		model.HoldGitInspectionActive:  "source inspection is still running",
		model.HoldGitCheckpointFailed:  "Git metadata could not be protected",
		model.HoldGitChangesUndone:     "Git metadata changes were undone",
		model.HoldGitRestorationFailed: "Git metadata could not be restored",
	} {
		t.Run(reason, func(t *testing.T) {
			f := heldFixture(t)
			f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
				return apicontract.ExecResult{}, model.HoldGitInspectionError(id)
			}
			call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := call(t.Context()); err == nil {
					t.Fatal("expected refusal")
				}
			}
			r, err := f.store.Run(t.Context(), runID)
			if err != nil || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Cause == "dispatch_unknown" || f.store.Calls()["RefuseHold"] != 2 {
				t.Fatal(r.Assistance, f.store.Calls(), err)
			}
			assertRefusedExecBanner(t, f, r.Assistance.Cycles[0], reason)
		})
	}
}

func assertRefusedExecBanner(t *testing.T, f *fixture, c model.AssistCycle, reason string) {
	t.Helper()
	audits, ids := execAuditRows(t, f)
	if len(ids) != 2 {
		t.Fatal("missing exec audit", ids)
	}
	banner := stateport.AssistBanner(c, audits, "")
	for _, id := range ids {
		if !strings.Contains(banner, fmt.Sprintf("audit %d] -> refused: %s\n", id, reason)) {
			t.Fatal("banner lost the recorded refusal", banner)
		}
	}
}
