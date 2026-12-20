package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

type nativeResumeOutcome struct {
	code       int
	phase      wf.NodePhase
	afterClose bool
}

func TestResumeNativeReceiptCLIAndMCP(t *testing.T) {
	t.Parallel()
	for _, transport := range []string{"CLI", "MCP"} {
		for _, outcome := range []nativeResumeOutcome{{0, wf.NodeSucceeded, false}, {7, wf.NodeFailed, false}, {0, wf.NodeError, false}, {7, wf.NodeError, false}, {0, wf.NodeSucceeded, true}} {
			name := fmt.Sprintf("%s/%s/exit%d", transport, outcome.phase, outcome.code)
			if outcome.afterClose {
				name += "/receipt-after-close"
			}
			t.Run(name, func(t *testing.T) { checkNativeResumeTransport(t, transport, outcome) })
		}
	}
}

func checkNativeResumeTransport(t *testing.T, transport string, outcome nativeResumeOutcome) {
	t.Helper()
	f := newHeldStatusFixture(t)
	checkpointTransport(t, &f.config)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	h := holds[0]
	checkDispatch := nativeResumeTransport(t, f, h, outcome)
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	server := liveLogAPI(t, f.svc.Bindings())
	synctest.Test(t, func(t *testing.T) {
		var raw []byte
		if transport == "CLI" {
			if status := app.run(t.Context(), []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json"}); status != 0 {
				t.Fatal(status, out.String(), diagnostic.String())
			}
			raw = out.Bytes()
		} else {
			raw = heldStatusTool(t, server, "run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: 1})
		}
		var result apicontract.ResumeResult
		if err := json.Unmarshal(raw, &result); err != nil || result.Run != f.run.ID || result.Mode != "held" || result.Cycle != 1 {
			t.Fatal(string(raw), err)
		}
	})
	checkDispatch()
	assertUnobservedNativeResume(t, f)
}

func nativeResumeTransport(t *testing.T, f *heldStatusFixture, h model.LiveHold, result nativeResumeOutcome) func() {
	t.Helper()
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	dispatches := 0
	closed := false
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if dispatches > 0 {
			if result.afterClose && !closed {
				closed = true
				_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"closed","generation":1,"operation_id":"cycle-1"}`)
				return err
			}
			if result.afterClose {
				publishNativeResumeReceipt(t, f, h, result)
			}
			return errors.New(`container not found ("main")`)
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		dispatches++
		if !result.afterClose {
			publishNativeResumeReceipt(t, f, h, result)
		}
		return errors.New("exec reply lost")
	}
	return func() {
		t.Helper()
		if dispatches != 1 || pods.Deletes != 0 {
			t.Fatal("dispatch replayed or replaced", dispatches, pods.Deletes)
		}
	}
}

func publishNativeResumeReceipt(t *testing.T, f *heldStatusFixture, h model.LiveHold, result nativeResumeOutcome) {
	t.Helper()
	pods := f.config.Pods.(*argofake.Pods)
	outcome := "passed"
	if result.code != 0 {
		outcome = "failed"
	}
	value := map[string]any{"pod_uid": h.PodUID, "generation": h.Generation, "outcome": "", "result": model.HoldResult{Generation: h.Generation, OperationID: "cycle-1", Outcome: outcome, ExitCode: result.code}}
	if result.code == 0 {
		value["outcome"] = "passed"
	}
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	native := f.config.Workflows.(*patchWorkflows)
	n := native.Object.Status.Nodes[h.NodeID]
	n.Phase = result.phase
	if result.phase == wf.NodeError {
		pods.Object.Status.ContainerStatuses = append(pods.Object.Status.ContainerStatuses, core.ContainerStatus{Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1}}})
	}
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(body))}}}
	native.Object.Status.Nodes[n.ID] = n
}

func assertUnobservedNativeResume(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || len(r.Assistance.Cycles) != 1 {
		t.Fatal(r.Assistance, err)
	}
	c := r.Assistance.Cycles[0]
	if c.Outcome != "open" || c.Cause == "dispatch_unknown" {
		t.Fatal("answer depended on observer or recorded unknown", c)
	}
}
