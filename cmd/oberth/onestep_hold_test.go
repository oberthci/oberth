package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestOneStepNativeHoldUsesShownName(t *testing.T) {
	for _, name := range []string{"build", "main"} {
		for _, cli := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cli=%t", name, cli), func(t *testing.T) {
				f, helper := oneStepNativeFixture(t, name)
				checkOneStepNamedLoop(t, oneStepLoop{f, helper, name, cli})
			})
		}
	}
}

func oneStepNativeFixture(t *testing.T, name string) (*heldStatusFixture, *productionHelper) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	document := strings.ReplaceAll(patchChannelWorkflow, "name: build", "name: "+name)
	document = strings.ReplaceAll(document, "entrypoint: build", "entrypoint: "+name)
	config, w := prepareHoldWorkflow(t, delivery, io.Discard, holdWorkflowFixture{document: document})
	configurePatchChannels(t, &config, w, delivery.o.c.clock.Now)
	n := w.Status.Nodes["node"]
	n.TemplateName, n.DisplayName = name, "controller-display"
	w.Status.Nodes[n.ID] = n
	pods := config.Pods.(*argofake.Pods)
	helper := &productionHelper{Pods: pods, generation: 1, since: delivery.o.c.clock.Now()}
	pods.ExecFunc, config.Pods = helper.exec, helper
	f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
	saveReaderStep(t, serverLogs{f.owner}, f.run, stepmodel.RunStep{Path: "", Name: name, Status: stepmodel.StepRunning, AttemptCount: 1, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()}, Attempts: []stepmodel.StepAttempt{{NodeID: n.ID, PodName: pods.Object.Name, Status: stepmodel.StepRunning}}})
	entry := runlog.ContainerLog{NodeID: n.ID, Step: "", PodUID: string(pods.Object.UID), PodName: pods.Object.Name, Namespace: pods.Object.Namespace, Container: "main", Main: true, State: runlog.Following}
	if err := f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	return f, helper
}

type oneStepLoop struct {
	status *heldStatusFixture
	helper *productionHelper
	name   string
	cli    bool
}

func checkOneStepNamedLoop(t *testing.T, loop oneStepLoop) {
	t.Helper()
	raw := loop.reserve(t)
	h := loop.list(t)
	checkOneStepViews(t, loop.status, loop.name)
	loop.inspect(t)
	chain := &productionChain{status: loop.status}
	patch := chain.readPatch(t, loop.name)
	if !strings.Contains(patch, "+fix 1") {
		t.Fatal(patch)
	}
	loop.resume(t, h)
	loop.finish(t, raw)
	loop.checkFinal(t, patch)
}

func (l oneStepLoop) reserve(t *testing.T) model.LiveHold {
	t.Helper()
	f := l.status
	f.observe(t)
	raw, err := f.published().LiveHolds(t.Context(), f.run)
	if err != nil || len(raw) != 1 || raw[0].Step != "" {
		t.Fatal("native identity changed", raw, err)
	}
	// An old server already stored this empty-path hold and reservation.
	if err := f.svc.ObserveHold(t.Context(), raw[0]); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Held(t.Context(), raw[0].HeldNotice); err != nil {
		t.Fatal(err)
	}
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: "", NodeID: raw[0].NodeID, PodUID: raw[0].PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "reserve", NativeUID: r.Origin.NativeUID(), Generation: 1}}
	if err := f.owner.c.store.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
	return raw[0]
}

func (l oneStepLoop) list(t *testing.T) model.LiveHold {
	t.Helper()
	f := l.status
	server := liveLogAPI(t, f.svc.Bindings())
	body := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	if l.cli {
		body = (&productionChain{status: f}).run(t, 0, "run", "hold", "list", f.run.ID, "--json")
	}
	var page apicontract.HoldPage
	if err := json.Unmarshal(body, &page); err != nil || len(page.Holds) != 1 || page.Holds[0].Step != l.name {
		t.Fatal("root hold must use the shown template name", string(body), err)
	}
	return page.Holds[0]
}

func (l oneStepLoop) inspect(t *testing.T) {
	t.Helper()
	f := l.status
	if l.cli {
		(&productionChain{status: f}).run(t, 0, "run", "hold", "exec", "--id", f.run.ID, "--step", l.name, "--argv", `["true"]`, "--json")
		return
	}
	call, err := f.svc.PrepareRunHoldExec(t.Context(), f.caller(), apicontract.RunHoldExecArgs{ID: f.run.ID, Step: l.name, Argv: []string{"true"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t.Context()); err != nil {
		t.Fatal("named exec lost the plan path", err)
	}
}

func (l oneStepLoop) resume(t *testing.T, h model.LiveHold) {
	t.Helper()
	f := l.status
	if l.cli {
		(&productionChain{status: f}).run(t, 0, "run", "resume", f.run.ID, "--step", l.name, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json")
		return
	}
	call, err := f.svc.PrepareRunResume(t.Context(), f.caller(), apicontract.RunResumeArgs{ID: f.run.ID, Step: l.name, PodUID: h.PodUID, HoldGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t.Context()); err != nil {
		t.Fatal("named resume lost the old reservation", err)
	}
}

func (l oneStepLoop) finish(t *testing.T, ended model.LiveHold) {
	t.Helper()
	f, helper := l.status, l.helper
	helper.results = []model.HoldResult{{Generation: 1, OperationID: "cycle-1", Outcome: "passed"}}
	ended.State, ended.Results = "passed", helper.results
	if err := f.svc.ReconcileHold(t.Context(), ended); err != nil {
		t.Fatal(err)
	}
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Step != "" || r.Assistance.Cycles[0].Outcome != "passed" || r.Assistance.StepCounts[""] != 1 || r.Assistance.Count != 1 {
		t.Fatal("name split the old cycle or counters", r.Assistance, err)
	}
	if helper.reruns != 1 || helper.execs != 1 {
		t.Fatal("name caused another dispatch", helper.reruns, helper.execs)
	}
	if err := f.owner.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	helper.Object.Status.ContainerStatuses = nil
}

func (l oneStepLoop) checkFinal(t *testing.T, patch string) {
	t.Helper()
	f := l.status
	server := liveLogAPI(t, f.svc.Bindings())
	var final apicontract.RunRecord
	if err := json.Unmarshal(heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), &final); err != nil || len(final.AssistCycles) != 1 || final.AssistCycles[0].Step != l.name || len(final.AssistSteps) != 1 || final.AssistSteps[0] != l.name {
		t.Fatal("public history lost the name", final, err)
	}
	// The name is a locator; the retained patch digest and bytes stay the same.
	if got := (&productionChain{status: f}).readPatch(t, l.name); got != patch {
		t.Fatal("renaming changed the retained patch", got, patch)
	}
}

func checkOneStepViews(t *testing.T, f *heldStatusFixture, name string) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	var record apicontract.RunRecord
	if err := json.Unmarshal(heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), &record); err != nil || record.Steps[0].Name != name || record.Holds[0].Step != name || record.AssistanceHeader.Step != name {
		t.Fatal("run_get uses another root name", record, err)
	}
	var page apicontract.RunPage
	if err := json.Unmarshal(heldStatusTool(t, server, "run_list", apicontract.RunListArgs{Held: true}), &page); err != nil || len(page.Runs) != 1 || page.Runs[0].Holds[0].Step != name {
		t.Fatal("list projection lost root name", page, err)
	}
	// The native DisplayName deliberately differs from the admitted template name.
	var log apicontract.LogResult
	if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", apicontract.RunLogsArgs{ID: f.run.ID, Step: name, Tail: new(true)}), &log); err != nil || !strings.Contains(log.Content, "original failure") {
		t.Fatal("log and hold selectors disagree", log, err)
	}
}
