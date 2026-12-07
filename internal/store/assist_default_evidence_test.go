package store

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRecordedAssistExcludedInVerdictTransaction(t *testing.T) {
	for _, evidence := range []string{"cycle", "held-abandoned", "held-expired"} {
		t.Run(evidence, func(t *testing.T) { checkRecordedAssistVerdict(t, evidence) })
	}
}

func checkRecordedAssistVerdict(t *testing.T, evidence string) {
	t.Helper()
	s, r := assistFixture(t)
	if evidence == "cycle" {
		r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
		// Simulate an out-of-band rerun: the cycle is independent of the cached flag.
		execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.assisted',json('false')) WHERE id='cycles'`)
	} else {
		e := model.AgentEvent{Kind: string(model.EventRunHeld), RunID: r.ID, Repo: r.Repo, At: s.options.Clock(), Summary: "run is held"}
		_, err := eventForTest(t.Context(), s, stateport.EventWrite{Event: e, Dedupe: evidence})
		requireOK(t, err)
		if evidence == "held-abandoned" {
			requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: "build", NodeID: "build", PodUID: "pod-build", Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: r.Origin.NativeUID(), Generation: 1}}))
		}
	}
	r, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if r.Origin.Assisted {
		t.Fatal("fixture did not isolate durable evidence")
	}
	u := stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed, ProjectCI: true}
	if err = s.Finish(t.Context(), stateport.Action{}, u); err == nil {
		t.Fatal("recorded intervention became CI evidence")
	}
	u.ProjectCI = false
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, u))
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !r.Origin.HasAssistance() || r.Origin.Assisted != (evidence == "cycle") || r.Status != stepmodel.RunPassed {
		t.Fatal("verdict lost native result or exclusion", r)
	}
	if err = s.PreparePublication(t.Context(), stateport.Action{Actor: "operator"}, publicationIntent(r)); err == nil {
		t.Fatal("recorded assist became publication evidence")
	}
}

func TestAssistCycleCommitSurvivesCrashBeforeDispatch(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer reopened.Close()
	r, err = reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !r.Origin.Assisted || r.Assistance.Count != 1 || r.Assistance.Cycles[0].Outcome != "open" {
		t.Fatal("undispatched cycle was lost on restart", r.Origin, r.Assistance)
	}
	requireOK(t, reopened.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	r, err = reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !r.Origin.HasAssistance() || r.Assistance.Cycles[0].Outcome != "unknown" {
		t.Fatal("undispatched cycle became clean evidence", r)
	}
}

func TestNeverHeldAssistRequestCanBeArchivedAndPurged(t *testing.T) {
	f := newPurgeStateFixture(t, false)
	execute(t, f.db.writer, `UPDATE runs SET origin=json_set(origin,'$.assist_requested',json('true')) WHERE id='run'`)
	// Re-commit a valid handoff with assistance available but unused.
	requireOK(t, f.db.CommitArchive(t.Context(), f.run.ID, f.snapshot.Proof))
	reason, err := f.db.LogProtection(t.Context(), f.run.ID)
	requireOK(t, err)
	if reason != archiveEligibilityUnknown {
		t.Fatal("unused availability protects logs", reason)
	}
	checkLogSnapshot(t, f.db)
	requireOK(t, f.db.BeginPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, "unused"))
	requireOK(t, f.db.FinishPurge(t.Context(), stateport.Action{Actor: "operator"}, f.run.ID, "unused"))
}

func TestRecordedAssistProtectsArchiveWithoutCachedFlag(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	execute(t, s.writer, `UPDATE runs SET origin=json_set(origin,'$.assisted',json('false')) WHERE id='cycles'`)
	reason, err := s.LogProtection(t.Context(), r.ID)
	requireOK(t, err)
	if reason != "inspection protects logs" {
		t.Fatal("cycle evidence lost retention protection", reason)
	}
	checkLogSnapshot(t, s, r.ID, "seed")
	if err = s.BeginPurge(t.Context(), stateport.Action{Actor: "operator"}, r.ID, "cycle"); err == nil {
		t.Fatal("cycle evidence was purgeable")
	}
}

func TestReviewUntouchedOfferDoesNotProtectLogs(t *testing.T) {
	for _, offer := range []bool{false, true} {
		t.Run(fmt.Sprint("offer=", offer), func(t *testing.T) {
			s, r := assistFixture(t)
			if offer {
				q := cycleIntent(r, "build", 1)
				q.Kind, q.Argv, q.TimeoutS, q.Cycle.Operation, q.Cycle.Outcome = "offer", nil, 0, "offer", "expired"
				r = cycleWriteForTest(t, s, "", q)
			}
			requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
			reason, err := s.LogProtection(t.Context(), r.ID)
			requireOK(t, err)
			if reason == "inspection protects logs" {
				t.Fatalf("untouched offer acquired permanent log protection: %q", reason)
			}
		})
	}
}
