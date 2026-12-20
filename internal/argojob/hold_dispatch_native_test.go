package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

func TestResumeRealInstantRerunBeforeCycleObservation(t *testing.T) {
	for _, code := range []int{0, 7} {
		for _, phase := range []wf.NodePhase{wf.NodeSucceeded, wf.NodeError} {
			if code != 0 && phase == wf.NodeSucceeded {
				phase = wf.NodeFailed
			}
			t.Run(fmt.Sprintf("%s/exit%d", phase, code), func(t *testing.T) {
				checkRealInstantResume(t, code, phase)
			})
		}
	}
}

func resumeCycleQuery(f *liveResumeFixture) stateport.HoldAction {
	h := f.request.Hold
	return stateport.HoldAction{RunID: f.request.Binding.RunID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{Generation: h.Generation}}
}

func TestResumeRecoveryRequiresMatchingNativeRecord(t *testing.T) {
	for _, change := range []string{"missing", "malformed", "wrong workflow", "wrong node", "wrong pod", "wrong receipt pod", "wrong generation", "wrong operation", "no result", "passed nonzero", "failed zero", "abandoned", "node restarted", "container restarted", "workflow read failure", "pod read failure", "stale cache only"} {
		for _, phase := range []wf.NodePhase{wf.NodeSucceeded, wf.NodeError} {
			t.Run(fmt.Sprintf("%s/%s", phase, change), func(t *testing.T) { checkNativeDispatchRecord(t, change, phase) })
		}
	}
}

func TestResumeRecoveryRequiresCompletedNativeNode(t *testing.T) {
	for _, phase := range []wf.NodePhase{wf.NodeRunning, wf.NodePending, wf.NodeSkipped, wf.NodeOmitted} {
		t.Run(string(phase), func(t *testing.T) { checkNativeDispatchRecord(t, "", phase) })
	}
}

func checkNativeDispatchRecord(t *testing.T, change string, phase wf.NodePhase) {
	t.Helper()
	f := liveResume(t)
	transport := f.pods.ExecFunc
	dispatched := false
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if dispatched {
			return errors.New("container already exited")
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		dispatched = true
		f.dispatches++
		mutateNativeDispatch(t, f, change, phase)
		return errors.New("lost exec reply")
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		err := e.HoldResume(t.Context(), f.request)
		if err == nil || publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" {
			t.Fatal("unproven native receipt accepted", err)
		}
	})
	if f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("recovery replayed or replaced", f.dispatches, f.pods.Deletes)
	}
}

func checkRealInstantResume(t *testing.T, code int, phase wf.NodePhase) {
	t.Helper()
	f := liveResume(t)
	realExec, receipt := argojob.InstantHoldTransportForTest(t, f.request.Hold, code)
	native := f.config.Workflows.(*fake.Workflows)
	// Retain a stale informer even after the controller collects the receipt.
	f.config.Cache.(*fake.Cache).WorkflowObject = native.Object.DeepCopy()
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "rerun" {
			return realExec(ctx, q)
		}
		f.dispatches++
		err := realExec(ctx, q)
		n := native.Object.Status.Nodes[f.request.Hold.NodeID]
		n.Phase = phase
		n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(receipt()))}}}
		native.Object.Status.Nodes[n.ID] = n
		f.pods.Object.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: int32(code)}}}}
		if phase == wf.NodeError {
			f.pods.Object.Status.ContainerStatuses = append(f.pods.Object.Status.ContainerStatuses, core.ContainerStatus{Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1}}})
		}
		cycle, readErr := f.config.Runs.AssistCycle(ctx, resumeCycleQuery(f))
		compositionOK(t, readErr)
		if cycle.Outcome != "open" || cycle.FinishedAt != nil {
			t.Fatal("fixture closed cycle before recovery", cycle)
		}
		t.Logf("real rerun exit=%d, native phase=%s, receipt=%s, durable cycle=%s", code, phase, receipt(), cycle.Outcome)
		return err
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		if err := e.HoldResume(t.Context(), f.request); err != nil {
			t.Fatal("native final receipt was not accepted before cycle observation", err)
		}
	})
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("rerun replayed or replaced", f.dispatches, f.writes, f.pods.Deletes)
	}
}

func nativeDispatchReceipt(t *testing.T, h model.LiveHold, change string) *wf.Outputs {
	t.Helper()
	result := model.HoldResult{Generation: 1, OperationID: "cycle-1", Outcome: "passed"}
	uid := h.PodUID
	switch change {
	case "wrong receipt pod":
		uid = "replacement"
	case "wrong generation":
		result.Generation++
	case "wrong operation":
		result.OperationID = "cycle-2"
	case "passed nonzero":
		result.ExitCode = 7
	case "failed zero":
		result.Outcome = "failed"
	case "abandoned":
		result.Outcome = "abandoned"
	}
	value := map[string]any{"pod_uid": uid, "generation": result.Generation, "outcome": "", "result": result}
	if result.Outcome == "passed" {
		value["outcome"] = "passed"
	}
	if change == "no result" {
		delete(value, "result")
	}
	body, err := json.Marshal(value)
	compositionOK(t, err)
	if change == "malformed" {
		body = []byte("invalid")
	}
	return &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(body))}}}
}

func mutateNativeDispatch(t *testing.T, f *liveResumeFixture, change string, phase wf.NodePhase) {
	t.Helper()
	native := f.config.Workflows.(*fake.Workflows)
	n := native.Object.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = phase
	n.Outputs = nativeDispatchReceipt(t, f.request.Hold, change)
	switch change {
	case "node restarted":
		n.FailedPodRestarts = 1
	case "container restarted":
		f.pods.Object.Status.ContainerStatuses[0].RestartCount = 1
	}
	switch change {
	case "missing":
		n.Outputs = nil
	case "wrong workflow":
		native.Object.UID = "replacement"
	case "wrong node":
		n.ID = "replacement"
	case "wrong pod":
		f.pods.Object.UID = "replacement"
	case "workflow read failure":
		native.GetError = errors.New("unavailable")
	case "pod read failure":
		f.pods.GetFunc = func() (*core.Pod, error) { return nil, errors.New("unavailable") }
	}
	native.Object.Status.Nodes[f.request.Hold.NodeID] = n
	if change == "stale cache only" {
		f.config.Cache.(*fake.Cache).WorkflowObject = native.Object.DeepCopy()
		n.Outputs = nil
		native.Object.Status.Nodes[n.ID] = n
	}
}
