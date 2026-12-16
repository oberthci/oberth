package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPublicFrozenAssistanceExclusion(t *testing.T) {
	t.Parallel()
	for _, phase := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed, stepmodel.RunPassed} {
		t.Run(string(phase), func(t *testing.T) {
			checkPublicFrozenExclusion(t, phase)
		})
	}
}

func checkPublicFrozenExclusion(t *testing.T, phase stepmodel.RunStatus) {
	t.Helper()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Assistance.Cycles[0]
	q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "finish", Outcome: "abandoned", NativeUID: c.NativeUID, Generation: c.Generation}}
	if err := f.owner.c.store.Assist(t.Context(), stateport.Action{Actor: "native"}, q); err != nil {
		t.Fatal(err)
	}
	if phase != stepmodel.RunRunning {
		r, err = f.owner.c.store.Run(t.Context(), r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.owner.c.store.Finish(t.Context(), stateport.Action{Actor: "native"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: phase}); err != nil {
			t.Fatal(err)
		}
	}
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: r.ID})
	t.Run("MCP", func(t *testing.T) { checkFrozenPublicRun(t, raw) })
	t.Run("web", func(t *testing.T) {
		checkFrozenPublicRun(t, siblingWebRead(t, server, "/api/runs/"+r.ID+"?view=dashboard", ""))
	})
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "get", r.ID, "--json"})
	if code != 0 {
		t.Fatal(code, diagnostic)
	}
	t.Run("CLI JSON", func(t *testing.T) { checkFrozenPublicRun(t, []byte(out)) })
	out, diagnostic, code = runAgreementCLI(t, f, []string{"run", "get", r.ID})
	t.Run("CLI text", func(t *testing.T) {
		if code != 0 || strings.Contains(out, "held · root") {
			t.Fatal("CLI held header disagrees with run status", code, out, diagnostic)
		}
	})
	checkStoredFrozenExclusion(t, f)
}

func checkStoredFrozenExclusion(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || r.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: "held", Step: ""}) {
		t.Fatal("read changed stored exclusion", r.Origin.AssistanceExclusion, err)
	}
}

func checkFrozenPublicRun(t *testing.T, raw []byte) {
	t.Helper()
	var r apicontract.RunRecord
	if err := json.Unmarshal(raw, &r); err != nil || r.AssistanceExclusion != (model.AssistanceExclusion{Reason: "held", Step: "build"}) {
		t.Fatal("wire lost readable root exclusion", string(raw), err)
	}
	wantHeader := model.AssistanceExclusion{}
	if r.AssistanceHeader != wantHeader {
		t.Fatal("display header changed frozen evidence or retained terminal hold", string(raw))
	}
	if r.Status == stepmodel.RunRunning && (r.DisplayReason != model.HoldClosedReason || r.Steps[0].DisplayReason != model.HoldClosedReason) {
		t.Fatal("current hold state missing from display reasons", string(raw))
	}
}

func TestPublicHoldRefusalReasons(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"never held", "not requested", "wrong run", "wrong closed run", "missing pod", "wrong step", "failed step", "failed pod", "failed generation", "failed note"} {
		t.Run(scenario, func(t *testing.T) { checkPublicHoldRefusalReason(t, scenario) })
	}
}

func checkPublicHoldRefusalReason(t *testing.T, scenario string) {
	t.Helper()
	f := newHeldStatusFixture(t)
	rows, reason, remedy := holdReasonScenario(t, f, scenario)
	useHoldReasonRows(t, f, rows)
	server := liveLogAPI(t, f.svc.Bindings())
	for _, tc := range holdReasonActions(f.run.ID, scenario, reason, remedy) {
		q := tc.q
		if scenario == "not requested" && q.name == "run_resume" {
			q.reason, q.remedy = "run cannot resume", "Push the fix with -o oberth.run=1 for a full unassisted run."
		}
		t.Run(q.name+"/MCP", func(t *testing.T) { checkHoldRefusalMCP(t, server, q) })
		t.Run(q.name+"/CLI", func(t *testing.T) {
			_, diagnostic, code := runAgreementCLI(t, f, tc.words)
			if code != 1 || !strings.Contains(diagnostic, q.reason) || !strings.Contains(diagnostic, q.remedy) {
				t.Fatal("CLI refusal differs", tc.words, code, diagnostic)
			}
		})
	}
	after, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || after.Assistance.Count != 0 || after.Origin.Assisted || len(after.Assistance.Cycles) != 0 {
		t.Fatal("refusal wrote assistance", after.Assistance, err)
	}
}

func holdReasonScenario(t *testing.T, f *heldStatusFixture, scenario string) ([]model.LiveHold, string, string) {
	t.Helper()
	r := f.run
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, Step: "build", NodeID: "node", PodUID: "pod", Generation: 1, Actionable: true}, PodName: "pod", State: "held"}
	rows := []model.LiveHold{}
	reason, remedy := "no active hold", model.HoldGoneRemedy
	switch scenario {
	case "not requested":
		r.Origin.AssistRequested = false
		raw, err := json.Marshal(r.Origin)
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := sql.Open("sqlite", f.owner.c.config.DatabaseFile)
		if err != nil {
			t.Fatal(err)
		}
		defer sqlDB.Close()
		if _, err := sqlDB.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id=?`, string(raw), r.ID); err != nil {
			t.Fatal(err)
		}
		reason, remedy = "assistance not requested", "Start a new run with -o oberth.assist=1 before using hold actions."
	case "wrong run", "wrong closed run", "missing pod":
		if scenario != "missing pod" {
			h.RunID = "other"
		} else {
			h.PodUID = ""
		}
		if scenario == "wrong closed run" {
			h.Reason = model.HoldClosedReason
		}
		rows = []model.LiveHold{h}
		reason, remedy = "hold does not match run", model.HoldRetryRemedy
	case "wrong step":
		h.Step = "other"
		rows = []model.LiveHold{h}
		reason, remedy = "No hold matches the selected step.", "List the run's active holds and use a step name exactly as listed."
	}
	if strings.HasPrefix(scenario, "failed ") {
		if err := f.owner.c.store.Finish(t.Context(), stateport.Action{Actor: "native"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}); err != nil {
			t.Fatal(err)
		}
		reason, remedy = "failed run needs terminal resume", "Use the fix commit; omit step, from_step, pod UID, generation and note."
	}
	return rows, reason, remedy
}

func useHoldReasonRows(t *testing.T, f *heldStatusFixture, rows []model.LiveHold) {
	t.Helper()
	// Inject only the observed hold rows; real service decisions, SQL, CLI and MCP remain in use.
	db := f.owner.c.store
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: f.owner.cache, HoldStore: db, Runs: db, Catalog: db, Events: db,
		Authority: heldStatusAuthority{}, Git: f.owner, Source: serviceSource{f.owner.wiring, "refs/heads/main"}, Starter: f.owner.wiring, Exec: f.owner, Logs: serverLogs{f.owner},
		Holds: contracttest.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) { return rows, nil }},
		Now:   f.owner.c.clock.Now, NewID: func() string { return "hold-reason" }, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) }, OnError: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	f.svc = svc
}

type holdReasonAction struct {
	q     holdRefusalCase
	words []string
}

func holdReasonActions(id, scenario, reason, remedy string) []holdReasonAction {
	resume := apicontract.RunResumeArgs{ID: id, Step: "build", PodUID: "pod", HoldGeneration: 1}
	words := []string{"run", "resume", id, "--step", "build", "--pod-uid", "pod", "--hold-generation", "1"}
	if strings.HasPrefix(scenario, "failed ") {
		resume = apicontract.RunResumeArgs{ID: id}
		flag, value := "--step", "build"
		switch scenario {
		case "failed step":
			resume.Step = value
		case "failed pod":
			flag, value, resume.PodUID = "--pod-uid", "pod", "pod"
		case "failed generation":
			flag, value, resume.HoldGeneration = "--hold-generation", "1", 1
		case "failed note":
			flag, value, resume.Note = "--note", "fix", "fix"
		}
		words = []string{"run", "resume", id, flag, value}
	}
	cases := []holdReasonAction{
		{holdRefusalCase{"run_resume", resume, reason, remedy}, words},
	}
	if !strings.HasPrefix(scenario, "failed ") {
		cases = append(cases,
			holdReasonAction{holdRefusalCase{"run_hold_exec", apicontract.RunHoldExecArgs{ID: id, Step: "build", Argv: []string{"true"}}, reason, remedy}, []string{"run", "hold", "exec", "--id", id, "--step", "build", "--argv", `["true"]`}},
			holdReasonAction{holdRefusalCase{"run_hold_release", apicontract.RunHoldReleaseArgs{ID: id, Step: "build", Category: "other", Reason: "source change"}, reason, remedy}, []string{"run", "hold", "release", "--id", id, "--step", "build", "--category", "other", "--reason", "source change"}})
	}
	return cases
}
