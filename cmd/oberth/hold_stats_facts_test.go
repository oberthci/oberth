package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPatchFactsStatsAgreeAcrossCLIMCPAndWeb(t *testing.T) {
	for _, outcome := range []string{"passed", "failed"} {
		t.Run(outcome, func(t *testing.T) { checkRepairStatsSurfaces(t, outcome) })
	}
}

func checkRepairStatsSurfaces(t *testing.T, outcome string) {
	t.Helper()
	f := newHeldStatusFixture(t)
	// The cohort's upper bound excludes a run admitted at exactly the same instant.
	now := f.owner.c.clock.Now().Add(time.Second)
	f.owner.c.clock.Now = func() time.Time { return now }
	f = heldStatusFor(t, f.owner, f.config, f.run.ID)
	pod := f.config.Cache.Pods(f.run.Origin.WorkflowName)[0]
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: string(pod.UID), Generation: 1, HeldSince: f.owner.c.clock.Now(), SecondsAfterOpen: 1200}, State: "held"}
	if err := (nativeReporter{owner: &serverOwners{service: f.svc}}).HoldResult(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	recordRepairStats(t, f, h, outcome)
	assertRepairStatsTransports(t, f, outcome)
}

func assertRepairStatsTransports(t *testing.T, f *heldStatusFixture, outcome string) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	compact := heldStatusTool(t, server, "run_hold_stats", apicontract.RunHoldStatsArgs{Since: "7d"})
	full := heldStatusTool(t, server, "run_hold_stats", apicontract.RunHoldStatsArgs{Since: "7d", View: "full"})
	request := httptest.NewRequest("GET", "/api/runs/hold-stats?since=7d&view=full", nil)
	request.Header.Set("Authorization", "Bearer valid")
	web := httptest.NewRecorder()
	server.Handler().ServeHTTP(web, request)
	if web.Code != 200 {
		t.Fatal(web.Code, web.Body.String())
	}
	cli, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "stats", "--since", "7d", "--json"})
	if code != 0 {
		t.Fatal(code, diagnostic)
	}
	if len(compact) >= 12000 || bytes.Contains(compact, []byte(`"repositories"`)) || bytes.Contains(compact, []byte(`"repaired_runs"`)) {
		t.Fatal("compact result includes detail rows or exceeds 12,000 bytes", len(compact))
	}
	successful := 0
	if outcome == "passed" {
		successful = 1
	}
	assertRepairStatsSurface(t, compact, successful)
	for _, raw := range [][]byte{full, web.Body.Bytes(), []byte(cli)} {
		stats := assertRepairStatsSurface(t, raw, successful)
		if len(stats.Repositories) != 1 || len(stats.RepairedRuns) != successful ||
			successful == 1 && stats.RepairedRuns[0].RunID != f.run.ID {
			t.Fatal("full statistics lost repository or repaired-run rows", stats.Repositories, stats.RepairedRuns)
		}
	}
}

func assertRepairStatsSurface(t *testing.T, raw []byte, successful int) apicontract.RunHoldStats {
	t.Helper()
	var got apicontract.RunHoldStats
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	c := got.Totals
	values := []int{c.HoldsOffered, c.HoldsOpened, c.HoldsNotOpened, c.HoldsNotOpenedTold, c.HoldsNotOpenedUntold, c.HoldsWithExecPatchOrResume, c.Resumes, c.StepsContinued, c.SuccessfulContinuations}
	if !slices.Equal(values, []int{1, 1, 0, 0, 0, 1, 1, 1, successful}) || !bytes.Contains(raw, []byte(`"successful_continuations"`)) {
		t.Fatal("surface changed continuation facts", c)
	}
	return got
}

func recordRepairStats(t *testing.T, f *heldStatusFixture, h model.LiveHold, outcome string) {
	t.Helper()
	for _, op := range []string{"exec", "resume", "finish"} {
		r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
		if err != nil {
			t.Fatal(err)
		}
		c := &stateport.AssistCycleChange{Operation: op, NativeUID: r.Origin.NativeUID(), Generation: 1}
		if op == "finish" {
			c.Outcome = outcome
			c.Exit = new(0)
			if outcome == "failed" {
				c.Exit = new(7)
			}
		}
		q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: c}
		if op == "exec" {
			q.Argv = []string{"true"}
			q.TimeoutS = 1
		}
		if err := f.owner.c.store.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
			t.Fatal(op, err)
		}
	}
}

func TestNativeReportedBlockRecordedBeforeAnyList(t *testing.T) {
	f := newHeldStatusFixture(t)
	pod := f.config.Cache.Pods(f.run.Origin.WorkflowName)[0]
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: string(pod.UID), Generation: 1, Reason: model.HoldSecretStepReason}, State: "held", PodName: pod.Name}
	reporter := nativeReporter{owner: &serverOwners{service: f.svc}}
	for range 2 {
		if err := reporter.HoldResult(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := f.owner.c.store.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.run.CreatedAt.Add(-time.Hour), Until: f.run.CreatedAt.Add(time.Hour)})
	if err != nil || len(stats.Totals.Refusals) != 1 || stats.Totals.Refusals[0] != (model.AssistReasonCount{Reason: model.HoldSecretStepReason, Count: 1}) || stats.Totals.HoldsNotOpenedUntold != 1 {
		t.Fatal("native report lost blocked/unreturned hold", stats, err)
	}
}
