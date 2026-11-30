package store

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func assistFixture(t *testing.T) (*Store, stateport.Run) {
	t.Helper()
	s := testStore(t)
	_, input := accepted(t, s, "seed")
	v := input.Prepared.View()
	v.RunID, v.Ref = "cycles", "refs/heads/topic"
	v.Plan.Entries = append(v.Plan.Entries, admissioncontract.PlanEntry{Path: "test", Name: "test"})
	input.Prepared, input.Request.Ref, input.Request.Assist = sealView(t, v), v.Ref, true
	input.Request.ReceiveID = "cycles"
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	b := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "cycle-workflow", UID: "native-cycle"}}
	requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, b))
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	return s, r
}

func cycleIntent(r stateport.Run, step string, generation int64) stateport.HoldAction {
	return stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: step, NodeID: step, PodUID: "pod-" + step, Kind: "cycle", Argv: []string{"diagnose"}, TimeoutS: 60,
		Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: r.Origin.NativeUID(), Generation: generation}}
}

func cycleWriteForTest(t *testing.T, s *Store, actor string, q stateport.HoldAction) stateport.Run {
	t.Helper()
	r, err := s.Run(t.Context(), q.RunID)
	requireOK(t, err)
	q.Revision = r.Revision
	requireOK(t, s.Assist(t.Context(), stateport.Action{Actor: actor}, q))
	r, err = s.Run(t.Context(), q.RunID)
	requireOK(t, err)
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

func TestAssistCycleClosesOnHigherGeneration(t *testing.T) {
	s, r := assistFixture(t)
	// Generation 1 has no row: its refusal must reach the generation guard.
	q := cycleIntent(r, "build", 2)
	cycleWriteForTest(t, s, "fixer", q)
	r = cycleWriteForTest(t, s, "observer", cycleResult(q, "lost"))
	head := independentHead(t, s.readers)
	for _, generation := range []int64{1, 2} {
		if err := s.Assist(t.Context(), stateport.Action{Actor: "late"}, cycleIntent(r, "build", generation)); err == nil {
			t.Fatal("older or closed generation reopened a cycle", generation)
		}
		got, err := s.Run(t.Context(), r.ID)
		requireOK(t, err)
		if !reflect.DeepEqual(r, got) || independentHead(t, s.readers) != head {
			t.Fatal("refused generation changed count, revision, history or audit head")
		}
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause='exec_failed' WHERE run_id=? AND seq=1`, r.ID)
	if err == nil {
		t.Fatal("terminal row was mutable through SQL")
	}
}

func TestAssistCycleAuditRollback(t *testing.T) {
	for _, table := range []string{"audit", "events"} {
		t.Run(table, func(t *testing.T) {
			s, r := assistFixture(t)
			before := independentHead(t, s.readers)
			execute(t, s.writer, `CREATE TRIGGER reject_cycle BEFORE INSERT ON `+table+` BEGIN SELECT RAISE(ABORT,'cycle write refused'); END`)
			q := cycleIntent(r, "build", 1)
			a := stateport.Action{Actor: "fixer"}
			if table == "events" {
				a.Events = []stateport.EventWrite{{Event: model.AgentEvent{Repo: r.Repo, RunID: r.ID, Kind: string(model.EventRunUpdated), Summary: "assisted"}, Dedupe: "assist"}}
			}
			if err := s.Assist(t.Context(), a, q); err == nil {
				t.Fatal("failed audit/event committed the cycle")
			}
			after, err := s.Run(t.Context(), r.ID)
			requireOK(t, err)
			if after.Origin.Assisted || after.Assistance.Count != 0 || after.Revision != r.Revision || independentHead(t, s.readers) != before {
				t.Fatal("failed transaction leaked cycle, taint, revision or audit", after.Assistance)
			}
			execute(t, s.writer, `DROP TRIGGER reject_cycle`)
			r = cycleWriteForTest(t, s, "fixer", q)
			q = cycleIntent(r, "build", 2)
			execute(t, s.writer, `CREATE TRIGGER reject_cycle BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'cycle write refused'); END`)
			if err := s.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err == nil {
				t.Fatal("failed higher-generation audit committed")
			}
			after, err = s.Run(t.Context(), r.ID)
			requireOK(t, err)
			if after.Assistance.Count != 1 || after.Assistance.Cycles[0].Outcome != "open" {
				t.Fatal("rollback leaked predecessor closure", after.Assistance)
			}
		})
	}
}

func TestAssistCycleConcurrentOpen(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- s.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q) })
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		}
	}
	r, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if winners != 1 || r.Assistance.Count != 1 {
		t.Fatal("concurrent requests did not serialize", winners, r.Assistance)
	}
}

func checkpointIntent(r stateport.Run, generation int64) stateport.HoldAction {
	q := cycleIntent(r, "build", generation)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "checkpoint", nil, 0
	q.Cycle.BeforeDigest, q.Cycle.AfterDigest = strings.Repeat("a", 64), strings.Repeat("b", 64)
	q.Cycle.Patch = &model.AssistPatch{Digest: strings.Repeat("c", 64), State: "sealed", Size: 123, Files: []string{"source.txt"}}
	return q
}

func TestAssistStorageGateOff(t *testing.T) {
	if admissioncontract.AssistEnabled {
		t.Fatal("cycle storage enabled assistance")
	}
}
