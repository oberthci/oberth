package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

func TestHoldTerminalOutcomeBeforeRunFinish(t *testing.T) {
	for _, outcome := range []string{"passed", "expired", "unknown", "wrong Pod", "wrong generation", "wrong operation", "malformed", "restarted", "write retry", "persistent write failure"} {
		t.Run(outcome, func(t *testing.T) { checkHoldTerminalFinish(t, outcome) })
	}
}

func checkHoldTerminalFinish(t *testing.T, outcome string) {
	t.Helper()
	p := defaultEvidenceAdmission(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = argojob.New(c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeFailed, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	exit := int32(7)
	if outcome == "passed" {
		n.Phase, w.Status.Phase, exit = wf.NodeSucceeded, wf.WorkflowSucceeded, 0
	}
	pod := nativePod(w, n, exit)
	if outcome == "restarted" {
		n.FailedPodRestarts = 1
	}
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1}, PodName: pod.Name}
	seedTerminalReceipt(t, &n, h, outcome)
	w.Status.Nodes[n.ID] = n
	r, err := s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, NodeID: n.ID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 1}}))
	svc := conditionalService(t, s, s)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.Cache = &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	attempts := 0
	c.Reporter = &reportSpy{HoldResultFunc: func(ctx context.Context, hold model.LiveHold) error {
		if failTerminalHoldWrite(outcome, &attempts) {
			return errors.New("receipt write unavailable")
		}
		return svc.ObserveHold(ctx, hold)
	}, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		defer cancel()
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	if err = observeTerminalHold(ctx, c, outcome, w.Name); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	r, err = s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	want := terminalHoldOutcome(t, outcome, attempts)
	if outcome == "persistent write failure" && (r.Diagnostic == nil || !r.Diagnostic.HoldReportUnavailable) {
		t.Fatal("persistent hold error missing from durable run", r.Diagnostic)
	}
	assertTerminalHoldCycles(t, r, want, outcome)
}

func assertTerminalHoldCycles(t *testing.T, r stateport.Run, want, outcome string) {
	t.Helper()
	wantCycles := 1
	if outcome == "wrong generation" {
		wantCycles = 2
	}
	if len(r.Assistance.Cycles) != wantCycles || r.Assistance.Cycles[0].Outcome != want || r.Assistance.Count != 1 || !r.Origin.HasAssistance() {
		t.Fatal("terminal outcome lost before durable finish", outcome, r.Assistance)
	}
	if wantCycles == 2 {
		c := r.Assistance.Cycles[1]
		if c.Generation != 2 || c.Outcome != "expired" || c.Actor != "" {
			t.Fatal("newer receipt was attributed to the old cycle or lost its offer", c)
		}
	}
}

func failTerminalHoldWrite(outcome string, attempts *int) bool {
	if outcome == "persistent write failure" || outcome == "write retry" && *attempts == 0 {
		*attempts++
		return true
	}
	return false
}

func observeTerminalHold(ctx context.Context, c argojob.Config, outcome, name string) error {
	if outcome != "persistent write failure" && outcome != "write retry" {
		return argojob.New(c).Run(ctx)
	}
	now := c.Now()
	c.Now = func() time.Time { return now }
	e := argojob.New(c)
	if err := e.RecoverChildrenForTest(ctx); err != nil {
		return err
	}
	for range 20 {
		e.ProcessForTest(ctx, name)
	}
	if ctx.Err() != nil && outcome == "persistent write failure" {
		return errors.New("informer burst exhausted hold retry budget without elapsed time")
	}
	for _, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		now = now.Add(delay)
		e.ProcessForTest(ctx, name)
	}
	return ctx.Err()
}

func terminalHoldOutcome(t *testing.T, outcome string, attempts int) string {
	t.Helper()
	switch outcome {
	case "wrong Pod", "wrong generation", "wrong operation", "malformed", "restarted":
		return "unknown"
	case "write retry":
		return "expired"
	case "persistent write failure":
		if attempts < 2 || attempts > 5 {
			t.Fatal("terminal hold reporting did not use bounded retries", attempts)
		}
		return "unknown"
	}
	return outcome
}

func seedTerminalReceipt(t *testing.T, n *wf.NodeStatus, h model.LiveHold, outcome string) {
	t.Helper()
	if outcome == "unknown" {
		return
	}
	value := map[string]any{"pod_uid": h.PodUID, "generation": h.Generation, "outcome": outcome}
	if outcome == "passed" || outcome == "wrong operation" {
		value["result"] = model.HoldResult{Generation: 1, OperationID: "cycle-1", Outcome: "passed", ExitCode: 0}
	}
	if outcome == "wrong Pod" {
		value["pod_uid"], value["outcome"] = "replacement", "expired"
	}
	if outcome == "wrong generation" {
		value["generation"], value["outcome"] = 2, "expired"
	}
	if outcome == "wrong operation" {
		value["outcome"], value["result"] = "passed", model.HoldResult{Generation: 1, OperationID: "cycle-2", Outcome: "passed"}
	}
	if outcome == "restarted" || outcome == "write retry" || outcome == "persistent write failure" {
		value["outcome"] = "expired"
	}
	body, err := json.Marshal(value)
	compositionOK(t, err)
	if outcome == "malformed" {
		body = []byte("not a receipt")
	}
	// The pinned controller collects the helper file as this native parameter.
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(body))}}}
}
