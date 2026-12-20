package service_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// One identity serves two agents: each names itself on the call. A refused
// resume followed by an accepted resume that passes reads passed, uncaused.
func TestFixResumeAccountingFollowsLastAnswerAndAgentLabel(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		return apicontract.ExecResult{}, nil
	}
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		return q.BeforeDispatch(ctx)
	}
	c := holdWorker()
	exec, err := f.s.PrepareRunHoldExec(t.Context(), c, apicontract.RunHoldExecArgs{Agent: "repair-a", ID: runID, Step: h.Step, Argv: []string{"true"}})
	if _, err = execute(t.Context(), exec, err); err != nil {
		t.Fatal(err)
	}
	claim, err := f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{Agent: "repair-b", ID: runID, Step: h.Step, HoldGeneration: h.Generation})
	if _, err = execute(t.Context(), claim, err); err != nil {
		t.Fatal(err)
	}
	resume := apicontract.RunResumeArgs{Agent: "repair-b", ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Commit: "1111111111111111111111111111111111111111"}
	refused, err := f.s.PrepareRunResume(t.Context(), c, resume)
	if _, err = execute(t.Context(), refused, err); err == nil {
		t.Fatal("expected the commit resume to be refused")
	}
	f.offset.Store(int64(time.Minute))
	resume.Commit = ""
	accepted, err := f.s.PrepareRunResume(t.Context(), c, resume)
	if _, err = execute(t.Context(), accepted, err); err != nil {
		t.Fatal(err)
	}
	finishFixResumeCycle(t, f, h, "passed")
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.AssistCycles) != 1 {
		t.Fatal(got, err)
	}
	if cycle := got.AssistCycles[0]; cycle.Outcome != "resumed, passed" || cycle.Cause != "" || cycle.RefusalCount != 1 {
		t.Fatalf("cycle outcome %q cause %q refusals %d; want passed, no cause, the refusal kept", cycle.Outcome, cycle.Cause, cycle.RefusalCount)
	}
	assertFixResumeAgents(t, f, db)
}

func assertFixResumeAgents(t *testing.T, f *fixture, db *store.Store) {
	t.Helper()
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-24 * time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.AssistAgentCount{{Agent: "repair-a", Actor: "worker", Opened: 1, RepairTried: 1}, {Agent: "repair-b", Actor: "worker", Opened: 1, RepairTried: 1, PatchOrResumeTried: 1, Resumed: 1, Passed: 1}}
	if !reflect.DeepEqual(stats.Totals.Agents, want) {
		t.Fatalf("agents %+v; want %+v", stats.Totals.Agents, want)
	}
}

func TestFixResumeAgentLabelIsBoundedOnEveryHoldAction(t *testing.T) {
	f := heldFixture(t)
	const agent = "not a label"
	_, claim := f.s.PrepareRunHoldClaim(t.Context(), workerCaller(), apicontract.RunHoldClaimArgs{Agent: agent, ID: runID, Step: "build", HoldGeneration: 1})
	_, exec := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{Agent: agent, ID: runID, Argv: []string{"true"}})
	_, resume := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{Agent: agent, ID: runID})
	for action, err := range map[string]error{"claim": claim, "exec": exec, "resume": resume} {
		if err == nil || !strings.Contains(err.Error(), "Invalid field: agent.") {
			t.Fatalf("%s: %v; want the refusal to name the field agent", action, err)
		}
	}
}

func finishFixResumeCycle(t *testing.T, f *fixture, h model.LiveHold, outcome string) {
	t.Helper()
	r, err := f.c.Runs.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "finish", Outcome: outcome, Exit: new(0), NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
	if err = f.c.HoldStore.Assist(t.Context(), stateport.Action{Actor: "native"}, q); err != nil {
		t.Fatal(err)
	}
}
