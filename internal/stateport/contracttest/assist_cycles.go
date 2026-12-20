package contracttest

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func assistCycleSuite(t *testing.T, factory func(*testing.T) RunFixture) {
	for name, check := range map[string]func(*testing.T, RunFixture){
		"release_completion":    checkHoldReleaseCompletion,
		"root_release_paths":    checkRootHoldReleasePaths,
		"patch_release_order":   checkPatchReleaseOrder,
		"patch_invalidation":    checkPatchInvalidation,
		"root_entrypoint":       checkCycleRootEntrypoint,
		"cycle_pages":           checkAssistCyclePages,
		"cycle_receipts":        checkCycleReceipts,
		"banner_failure":        checkCycleBannerFailure,
		"banner_offer_window":   checkBannerOfferWindow,
		"count_and_actors":      checkCycleCountAndActors,
		"pickup_actor":          checkPickupActor,
		"pickup_after_reserve":  checkPickupAfterReserve,
		"pickup_closed_reserve": checkPickupClosedReservation,
		"superseded_open_offer": checkSupersededOpenOffer,
		"cancel_open_offers":    checkCancelOpenOffers,
		"finish_resumed_hold":   checkFinishEndsResumedHold,
		"native_offers":         checkNativeOffers,
		"pickup_without_fix":    checkPickupWithoutFix,
		"pickup_purge":          checkPickupPurge,
		"higher_generation":     checkCycleHigherGeneration,
		"refused_preflight":     checkCycleRefusedPreflight,
		"resume_reservation":    checkResumeReservation,
		"resume_intent":         checkResumeIntent,
		"completed_resume":      checkCompletedResume,
		"unchanged_observe":     checkCycleUnchangedObserve,
		"bounded_history":       checkCycleBoundedHistory,
		"history_read_path":     checkCycleHistoryReadPath,
		"closed_readiness":      checkClosedCycleReadiness,
	} {
		t.Run(name, func(t *testing.T) { check(t, factory(t)) })
	}
	t.Run("terminal_actions", func(t *testing.T) { checkCycleTerminalActions(t, factory) })
	t.Run("cancel_pending_release", func(t *testing.T) {
		t.Run("operator", func(t *testing.T) { checkCancelPendingReleases(t, factory(t), false) })
		t.Run("native", func(t *testing.T) { checkCancelPendingReleases(t, factory(t), true) })
	})
}

func assistCycleRun(t *testing.T, f RunFixture) stateport.Run { return assistCyclePlanRun(t, f, false) }
func assistCyclePlanRun(t *testing.T, f RunFixture, root bool) stateport.Run {
	t.Helper()
	b := batchFor(t, f, RunCase{ID: "cycles"})
	b.Runs[0].Request.Assist = new(true)
	v := f.Admit(t, "cycles", b.Runs[0].Request).View()
	if root {
		v.Plan.Entries[0].Path = ""
	}
	v.Plan.Entries = append(v.Plan.Entries, admissioncontract.PlanEntry{Path: "test", Name: "test"})
	p, err := admissioncontract.Seal(v)
	mustRun(t, err)
	b.Runs[0].Prepared = p
	result, err := f.Port.AcceptBatch(t.Context(), b)
	mustRun(t, err)
	r := result.Runs[0]
	return bindCycleRun(t, f, r)
}

func bindCycleRun(t *testing.T, f RunFixture, r stateport.Run) stateport.Run {
	t.Helper()
	native, ok := f.Port.(NativeStore)
	if !ok {
		t.Fatal("fixture lacks native binding")
	}
	return BindCycleRun(t, native, r)
}

// BindCycleRun gives cycle contract fixtures an exact native identity.
func BindCycleRun(t *testing.T, native NativeStore, r stateport.Run) stateport.Run {
	t.Helper()
	binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "cycle-" + r.ID, UID: "native-" + r.ID}}
	mustRun(t, native.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, binding))
	r, err := native.Run(t.Context(), r.ID)
	mustRun(t, err)
	return r
}

func cycleIntent(r stateport.Run, step string, generation int64) stateport.HoldAction {
	return stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: step, NodeID: step, PodUID: "pod-" + step, Kind: "cycle", Argv: []string{"diagnose"}, TimeoutS: 60,
		Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: r.Origin.NativeUID(), Generation: generation}}
}

func writeCycle(t *testing.T, f RunFixture, actor string, q stateport.HoldAction) stateport.Run {
	t.Helper()
	r, err := f.Port.Run(t.Context(), q.RunID)
	mustRun(t, err)
	q.Revision = r.Revision
	mustRun(t, moving(t, f).Assist(t.Context(), stateport.Action{Actor: actor}, q))
	r, err = f.Port.Run(t.Context(), q.RunID)
	mustRun(t, err)
	return r
}

func cycleResult(q stateport.HoldAction, outcome string) stateport.HoldAction {
	q.Cycle = &stateport.AssistCycleChange{NativeUID: q.Cycle.NativeUID, Generation: q.Cycle.Generation, Operation: "finish", Outcome: outcome}
	q.Argv, q.TimeoutS = nil, 0
	if outcome == "passed" {
		q.Cycle.Exit = new(0)
	}
	if outcome == "failed" {
		q.Cycle.Exit = new(7)
	}
	return q
}

func checkCycleCountAndActors(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	r = writeCycle(t, f, "first", q)
	if !r.Origin.Assisted || r.Assistance.Count != 1 || r.Assistance.Cycles[0].Outcome != "open" {
		t.Fatal("dispatch intent did not count and taint atomically", r.Assistance, r.Origin)
	}
	r = writeCycle(t, f, "second", q)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Actor != "first" {
		t.Fatal("another exec duplicated the cycle or changed its actor", r.Assistance)
	}
	for generation := int64(1); generation <= 3; generation++ {
		q = cycleIntent(r, "build", generation)
		r = writeCycle(t, f, "fixer", q)
		r = writeCycle(t, f, "fixer", cycleResult(q, "failed"))
	}
	q = cycleIntent(r, "test", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "resume", nil, 0
	r = writeCycle(t, f, "tester", q)
	if r.Assistance.Count != 4 || r.Assistance.Cycles[3].Actor != "tester" || !reflect.DeepEqual(r.Assistance.Steps, []string{"build", "test"}) {
		t.Fatal("resume without exec lost count, step order or attribution", r.Assistance)
	}
}

func checkCycleHigherGeneration(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	writeCycle(t, f, "first", q)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "resume", nil, 0
	r = writeCycle(t, f, "first", q)
	r = writeCycle(t, f, "second", cycleIntent(r, "build", 2))
	if r.Assistance.Count != 2 || r.Assistance.Cycles[0].Outcome != "unknown" || r.Assistance.Cycles[0].Cause != "generation_advanced" || r.Assistance.Cycles[0].FinishedAt == nil || r.Assistance.Cycles[1].Outcome != "open" {
		t.Fatal("lost resume reply blocked the next cycle or left its predecessor open", r.Assistance)
	}
	requireCycleRefusal(t, f, r, cycleResult(cycleIntent(r, "build", 1), "failed"))
	q = cycleIntent(r, "build", 4)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "observe", nil, 0
	r = writeCycle(t, f, "observer", q)
	if r.Assistance.Count != 2 || r.Assistance.Cycles[1].Outcome != "unknown" {
		t.Fatal("higher observed generation invented a cycle or left an old one open", r.Assistance)
	}
	q = cycleIntent(r, "build", 4)
	r = writeCycle(t, f, "second", q)
	r = writeCycle(t, f, "observer", cycleResult(q, "lost"))
	requireCycleRefusal(t, f, r, cycleResult(cycleIntent(r, "build", 4), "passed"))
	requireCycleRefusal(t, f, r, cycleIntent(r, "build", 3))
	requireCycleRefusal(t, f, r, cycleIntent(r, "build", 4))
}

func requireCycleRefusal(t *testing.T, f RunFixture, r stateport.Run, q stateport.HoldAction) {
	t.Helper()
	before := f.Audit(t)
	if err := moving(t, f).Assist(t.Context(), stateport.Action{Actor: "late"}, q); err == nil {
		t.Fatal("refused cycle transition succeeded")
	}
	got, err := f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	if !reflect.DeepEqual(r, got) || !reflect.DeepEqual(before, f.Audit(t)) {
		t.Fatal("refused transition changed count, revision, history or audit")
	}
}

func checkCycleRefusedPreflight(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for _, change := range []func(*stateport.HoldAction){
		func(q *stateport.HoldAction) { q.Cycle.NativeUID = "other-workflow" },
		func(q *stateport.HoldAction) { q.Revision-- },
		func(q *stateport.HoldAction) { q.Step = "unplanned" },
		func(q *stateport.HoldAction) { q.Cycle.Operation, q.Argv, q.TimeoutS = "checkpoint", nil, 0 },
	} {
		q := cycleIntent(r, "build", 1)
		change(&q)
		requireCycleRefusal(t, f, r, q)
	}
	if r.Assistance.Count != 0 || r.Origin.Assisted {
		t.Fatal("preflight fixture counted an intervention")
	}
}

func checkCycleUnchangedObserve(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	requireUnchangedObserve(t, f, r, 1)
	r = writeCycle(t, f, "first", cycleIntent(r, "build", 1))
	requireUnchangedObserve(t, f, r, 1)
	q := cycleIntent(r, "build", 2)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "observe", nil, 0
	r = writeCycle(t, f, "observer", q)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Outcome != "unknown" {
		t.Fatal("observation failed to close its predecessor", r.Assistance)
	}
	requireUnchangedObserve(t, f, r, 2)
}

func requireUnchangedObserve(t *testing.T, f RunFixture, r stateport.Run, generation int64) {
	t.Helper()
	q := cycleIntent(r, "build", generation)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "observe", nil, 0
	audits := f.Audit(t)
	ch := observeChanges(t, f.Port)
	a := stateport.Action{Actor: "observer", Events: []stateport.EventWrite{runEvent(r, "unchanged-observe")}}
	mustRun(t, moving(t, f).Assist(t.Context(), a, q))
	unchangedSignal(t, ch)
	got, err := f.Port.Run(t.Context(), r.ID)
	mustRun(t, err)
	page, err := f.Port.Events(t.Context(), stateport.EventFilter{Limit: 200})
	mustRun(t, err)
	if !reflect.DeepEqual(r, got) || !reflect.DeepEqual(audits, f.Audit(t)) || len(page.Events) != 0 {
		t.Fatal("unchanged observation wrote a revision, audit or event")
	}
}

func checkCycleBoundedHistory(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for generation := int64(1); generation <= 201; generation++ {
		r = writeCycle(t, f, "first", cycleIntent(r, "build", generation))
	}
	q := cycleIntent(r, "build", 201)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "checkpoint", nil, 0
	q.Cycle.Patch = &model.AssistPatch{State: "blocked", Files: []string{"source.txt"}}
	r = writeCycle(t, f, "first", q)
	if r.Assistance.Count != 201 || len(r.Assistance.Cycles) != 200 || r.Assistance.Cycles[199].Sequence != 200 || r.Assistance.Patch.Version != 201 {
		t.Fatal("bounded projection lost count or latest checkpoint", r.Assistance)
	}
	q = cycleResult(cycleIntent(r, "build", 201), "failed")
	r = writeCycle(t, f, "observer", q)
	r = writeCycle(t, f, "first", cycleIntent(r, "build", 202))
	if r.Assistance.Count != 202 || len(r.Assistance.Cycles) != 200 || r.Assistance.Patch.Version != 201 {
		t.Fatal("bounded read truncated stored history", r.Assistance)
	}
}

func checkCycleHistoryReadPath(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	r = writeCycle(t, f, "first", cycleIntent(r, "build", 1))
	for name, query := range map[string]func() (stateport.Run, error){
		"lookup":  func() (stateport.Run, error) { return f.Port.LookupRun(t.Context(), nil, r.ID) },
		"resolve": func() (stateport.Run, error) { return f.Port.ResolveRun(t.Context(), nil, r.ID) },
		"ref":     func() (stateport.Run, error) { return f.Port.RunByRef(t.Context(), nil, r.Ref) },
		"commit":  func() (stateport.Run, error) { return f.Port.RunByCommit(t.Context(), nil, *r.CommitSHA) },
	} {
		t.Run(name, func(t *testing.T) {
			got, err := query()
			mustRun(t, err)
			if !reflect.DeepEqual(got.Assistance, stateport.Run{}.Assistance) {
				t.Fatal("query loaded history outside Run")
			}
		})
	}
	rows, err := f.Port.Runs(t.Context(), stateport.RunFilter{Limit: 10})
	mustRun(t, err)
	if len(rows) != 1 || !reflect.DeepEqual(rows[0].Assistance, stateport.Run{}.Assistance) {
		t.Fatal("listing loaded history outside Run", rows)
	}
}

func checkCycleRootEntrypoint(t *testing.T, f RunFixture) {
	r := assistCyclePlanRun(t, f, true)
	q := cycleIntent(r, "", 1)
	q.NodeID, q.PodUID = "root", "pod-root"
	r = writeCycle(t, f, "fixer", q)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Step != "" {
		t.Fatal("root hold did not open an exact cycle", r.Assistance)
	}
	r = writeCycle(t, f, "observer", cycleResult(q, "failed"))
	q.Cycle.Generation = 2
	r = writeCycle(t, f, "fixer", q)
	if r.Assistance.Count != 2 || r.Assistance.Cycles[0].Outcome != "failed" {
		t.Fatal("root hold cannot repeat", r.Assistance)
	}
}

func checkPickupActor(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	for i, op := range []string{"exec", "resume"} {
		q := cycleIntent(r, "build", int64(i+1))
		q.Cycle.Operation, q.Argv, q.TimeoutS = "pickup", nil, 0
		r = writeCycle(t, f, "reader", q)
		if r.Assistance.Count != int64(i+1) || r.Assistance.Cycles[i].Actor != "reader" {
			t.Fatal("pickup lost count or reader", r.Assistance)
		}
		q.Cycle.Operation = op
		if op == "exec" {
			q.Argv, q.TimeoutS = []string{"true"}, 60
		}
		r = writeCycle(t, f, "fixer", q)
		r = writeCycle(t, f, "other", q)
		if r.Assistance.Count != int64(i+1) || r.Assistance.Cycles[i].Actor != "reader" {
			t.Fatal("first operator attribution changed", r.Assistance)
		}
		r = writeCycle(t, f, "native", cycleResult(q, "failed"))
	}
}
