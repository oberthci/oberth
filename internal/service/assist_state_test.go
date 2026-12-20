package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func assistState(t *testing.T, f *fixture, want string) {
	t.Helper()
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistLimit: 1})
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.Steps) < 1 || out.Steps[0].AssistState != want {
		t.Fatalf("assist state want %q: %+v, %v", want, out.Steps, err)
	}
}

func pickUpLog(t *testing.T, f *fixture) {
	t.Helper()
	read := f.logs.ReadFunc
	f.logs.ReadFunc = func(ctx context.Context, r stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		out, err := read(ctx, r, q)
		out.Selection = logcontract.Selector{Step: q.Step, StepSet: true, NodeID: q.NodeID}
		return out, err
	}
	defer func() { f.logs.ReadFunc = read }()
	call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), apicontract.RunLogsArgs{ID: runID, Step: "build"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
}

func TestAssistStateMultipleCycles(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	assistState(t, f, "")
	pickUpLog(t, f)
	assistState(t, f, "opened")
	f.restart(t)
	pickUpLog(t, f)
	r, _ := f.store.Run(t.Context(), runID)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Actor != caller().Identity {
		t.Fatal("pickup was not durable and idempotent", r.Assistance)
	}
	failThenPass(f, &h)
	for generation := int64(1); generation <= 2; generation++ {
		out, err := resumeLive(t, f, h)
		if err != nil || out.Cycle != generation {
			t.Fatal(out, err)
		}
		if err = f.s.ReconcileHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		want := "resumed, failed"
		if generation == 2 {
			want = "resumed, passed"
		}
		assistState(t, f, want)
		checkPublicCycleWord(t, f, generation, want)
		checkListedEndWord(t, f, generation, want)
		checkHoldEndEventWord(t, f, generation, want)
	}
	// An early page must not hide the second cycle's success.
	r, _ = f.store.Run(t.Context(), runID)
	if r.Assistance.Count != 2 || r.Assistance.Cycles[0].Outcome != "failed" || r.Assistance.Cycles[1].Outcome != "passed" {
		t.Fatal(r.Assistance)
	}
	if !r.Origin.Assisted {
		t.Fatal("live fix lost run taint")
	}
	checkPassedRepairHeader(t, f)
	checkResumeOutcomeCounts(t, f)
	// Native step status and the recorded hold outcome are independent.
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed}})
	assistState(t, f, "resumed, passed")
}

func checkPassedRepairHeader(t *testing.T, f *fixture) {
	t.Helper()
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || got.Status != stepmodel.RunRunning || got.AssistanceHeader.Reason != "" || got.AssistanceExclusion.Reason != model.AssistanceHeld {
		t.Fatal("passed repair retained a live held header or lost exclusion", got, err)
	}
}

func failThenPass(f *fixture, hold *model.LiveHold) {
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, selected model.LiveHold, q service.HoldResumption) error {
		operation, err := acceptHeldDispatch(ctx, q)
		if err != nil {
			return err
		}
		result := "failed"
		exit := 7
		if selected.Generation == 2 {
			result = "passed"
			exit = 0
		}
		hold.Results = append(hold.Results, model.HoldResult{Generation: selected.Generation, OperationID: operation, Outcome: result, ExitCode: exit})
		if result == "failed" {
			hold.Generation++
			hold.State = "held"
		} else {
			hold.State = "passed"
		}
		if result == "passed" {
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepPassed}})
		}
		f.holds.setLive(runID, []model.LiveHold{*hold})
		return nil
	}
}

func TestAssistStateAbandonAndExpiry(t *testing.T) {
	for _, pickup := range []bool{false, true} {
		for _, ending := range []string{"abandon", "expired", "failed"} {
			t.Run(fmt.Sprint(ending, pickup), func(t *testing.T) { checkAssistEnding(t, ending, pickup) })
		}
	}
}

func TestClaimedExpiryCycleOutcome(t *testing.T) {
	f, _, h := endingFixture(t)
	if _, err := claimHold(t, f, holdWorker(), nil); err != nil {
		t.Fatal(err)
	}
	endHoldAction(t, f, h, "expired")
	checkPublicCycleWord(t, f, h.Generation, "expired")
}

func checkAssistEnding(t *testing.T, ending string, pickup bool) {
	t.Helper()
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	if pickup {
		pickUpLog(t, f)
	}
	switch ending {
	case "abandon":
		call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{Category: "outside-container", ID: runID, Reason: "cannot fix live"})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	case "expired":
		h.State = "expired"
		if err := f.s.ReconcileHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	case "failed":
		f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed}})
	}
	assistState(t, f, expectedAssistEnding(ending, pickup))
	r, err := f.store.Run(t.Context(), runID)
	wantCount := int64(0)
	if pickup {
		wantCount = 1
	}
	if err != nil || r.Origin.Assisted != pickup || r.Assistance.Count != wantCount {
		t.Fatal("untouched ending invented assistance", r, err)
	}
}

// ReconcileHold alone sees cycles. ObserveHold records unopened expiry.
func expectedAssistEnding(ending string, opened bool) string {
	switch {
	case ending == "abandon":
		return "released"
	case ending == "expired" && opened:
		return "expired"
	default:
		return ""
	}
}

func TestAssistPickupReadsUseAgentPolicyAndSelectedStep(t *testing.T) {
	for _, read := range []string{"list", "log", "containers", "other step", "other node", "read error", "human", "unknown", "revoked", "expired", "passed", "failed", "rerunning", "lost"} {
		t.Run(read, func(t *testing.T) { checkPickupRead(t, read) })
	}
}

func checkPickupRead(t *testing.T, read string) {
	t.Helper()
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	if read == "unknown" {
		h.AvailabilityUnknown = true
	}
	if slices.Contains([]string{"expired", "passed", "failed", "rerunning", "lost"}, read) {
		h.State = read
	}
	f.holds.setLive(runID, []model.LiveHold{h})
	if read == "human" {
		f.store.Policies[caller().Fingerprint] = service.KeyPolicy{}
	}
	var err error
	switch read {
	case "list", "human", "unknown", "revoked", "expired", "passed", "failed", "rerunning", "lost":
		err = pickupListRead(t, f, read)
	default:
		err = pickupLogRead(t, f, read)
	}
	if (err != nil) != (read == "revoked" || read == "read error") {
		t.Fatal(err)
	}
	want := ""
	if read == "log" {
		want = "opened"
	}
	// Restore authority solely for the assertion read.
	f.store.Actors[caller().Fingerprint] = caller()
	assistState(t, f, want)
}

func pickupListRead(t *testing.T, f *fixture, read string) error {
	t.Helper()
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if read == "revoked" {
		delete(f.store.Actors, caller().Fingerprint)
	}
	_, err = execute(t.Context(), call, err)
	return err
}

func pickupLogRead(t *testing.T, f *fixture, read string) error {
	t.Helper()
	q := apicontract.RunLogsArgs{ID: runID, Step: "build", NodeID: "node"}
	f.logs.ReadFunc = func(_ context.Context, _ stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Selection: logcontract.Selector{Step: q.Step, StepSet: q.Step != "", NodeID: q.NodeID}}, nil
	}
	switch read {
	case "containers":
		q.Containers = true
	case "other step":
		q.Step, q.NodeID = "other", ""
	case "other node":
		q.NodeID = "other"
	case "read error":
		f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
			return apicontract.LogResult{}, fmt.Errorf("unavailable")
		}
	}
	call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), call, err)
	return err
}

func TestAssistLogPickupUsesResolvedSelection(t *testing.T) {
	for _, name := range []string{"display name", "default focus", "exact node", "unknown selection"} {
		t.Run(name, func(t *testing.T) { checkResolvedLogPickup(t, name) })
	}
}

func checkResolvedLogPickup(t *testing.T, name string) {
	t.Helper()
	f := heldFixture(t)
	first, second := fixtureHold(runID), fixtureHold(runID)
	first.State, second.State = "held", "held"
	second.Step, second.NodeID, second.PodUID = "test", "test-node", "test-pod"
	f.holds.setLive(runID, []model.LiveHold{first, second})
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{
		{Path: first.Step, Status: stepmodel.StepRunning},
		{Path: second.Step, Status: stepmodel.StepRunning},
	})
	q := apicontract.RunLogsArgs{ID: runID}
	selection := logcontract.Selector{Step: "test", StepSet: true}
	switch name {
	case "display name":
		q.Step = "test display name"
	case "exact node":
		q.NodeID, selection.NodeID, selection.StepSet = "test-node", "test-node", false
	case "unknown selection":
		selection = logcontract.Selector{}
	}
	f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Selection: selection}, nil
	}
	call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	out, err := execute(t.Context(), get, err)
	if err != nil || len(out.Steps) != 2 {
		t.Fatal(out, err)
	}
	want := "opened"
	if name == "unknown selection" {
		want = ""
	}
	if out.Steps[0].AssistState != "" || out.Steps[1].AssistState != want {
		t.Fatal("pickup did not match resolved selection", out.Steps)
	}
}

func checkPublicCycleWord(t *testing.T, f *fixture, generation int64, want string) {
	t.Helper()
	view := readHoldRun(t, f)
	for _, c := range view.AssistCycles {
		if c.Generation == generation && c.Outcome == want {
			return
		}
	}
	t.Fatalf("cycle %d want %q: %+v", generation, want, view.AssistCycles)
}

func checkListedEndWord(t *testing.T, f *fixture, generation int64, want string) {
	t.Helper()
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	for _, end := range page.HoldEnds {
		if end.Generation == generation && end.Outcome == want {
			return
		}
	}
	t.Fatalf("generation %d want %q: %+v", generation, want, page.HoldEnds)
}

func checkHoldEndEventWord(t *testing.T, f *fixture, generation int64, want string) {
	t.Helper()
	for _, own := range []bool{false, true} {
		q := apicontract.EventsWaitArgs{Own: own, Snapshot: true, AfterID: new(int64(0)), RunIDs: []string{runID}, Kinds: []string{"run.hold_ended"}}
		call, err := f.s.PrepareEventsWait(t.Context(), workerCaller(), q)
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Events) != int(generation) {
			t.Fatal("event history has a missing or duplicate hold end", page.Events, err)
		}
		event := page.Events[len(page.Events)-1]
		if own {
			if !strings.HasPrefix(event.Summary, "Run "+runID+" step build hold "+want) {
				t.Fatal("standing watch lost the outcome", event.Summary)
			}
			continue
		}
		var end model.HoldEnd
		if err := json.Unmarshal(event.Data, &end); err != nil || end.Generation != generation || end.Outcome != want || event.Summary != "hold "+want {
			t.Fatal("event history lost the exact hold outcome", end, event.Summary, err)
		}
	}
}

func checkResumeOutcomeCounts(t *testing.T, f *fixture) {
	t.Helper()
	f.offset.Store(int64(time.Minute))
	call, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{Since: "7d"})
	stats, err := execute(t.Context(), call, err)
	if c := stats.Totals; err != nil || c.HoldsResumed != 2 || c.HoldsPassed != 1 || c.HoldsFailed != 1 || c.HoldsOpened != 2 {
		t.Fatal("resumed holds did not retain both results and the opened total", c, err)
	}
}

func TestCancelledHoldUsesSameWordInRunListEventsAndStats(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: runID, Revision: r.Revision}); err != nil {
		t.Fatal(err)
	}
	f.holds.setLive(runID, nil)
	assistState(t, f, "cancelled")
	checkListedEndWord(t, f, h.Generation, "cancelled")
	checkHoldEndEventWord(t, f, h.Generation, "cancelled")
	f.offset.Store(int64(time.Minute))
	call, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{Since: "7d"})
	stats, err := execute(t.Context(), call, err)
	if c := stats.Totals; err != nil || c.CancelledWhileHeld != 1 || c.HoldsOpened != 0 || !slices.Equal(c.NotOpenedReasons, []model.AssistReasonCount{{Reason: "cancelled", Count: 1}}) {
		t.Fatal("cancelled hold did not retain its outcome and unopened count", c, err)
	}
}
