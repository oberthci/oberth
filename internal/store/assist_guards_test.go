package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"

	"github.com/oberthci/oberth/internal/stateport"
)

const duplicateAssistCycle = `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome)
SELECT run_id,?,step,actor,native_uid,?,pod_uid,?,started_at,finished_at,outcome FROM assist_cycles WHERE run_id=? AND seq=1`

func TestAssistCyclePrimaryKey(t *testing.T) {
	s, r := closedCycleFixture(t)
	// Identity and open-node constraints cannot reject this different, terminal identity.
	_, err := s.writer.ExecContext(t.Context(), duplicateAssistCycle, 1, "another-node", 3, r.ID)
	if err == nil {
		t.Fatal("duplicate sequence bypassed the primary key")
	}
}

func TestAssistCycleIdentityUnique(t *testing.T) {
	s, r := closedCycleFixture(t)
	// Fresh sequence and a terminal outcome exclude the primary key and open-node index.
	_, err := s.writer.ExecContext(t.Context(), duplicateAssistCycle, 2, "build", 1, r.ID)
	if err == nil {
		t.Fatal("duplicate hold identity bypassed identity uniqueness")
	}
}

func TestAssistCycleOneOpenPerNode(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 1))
	// Fresh sequence and generation exclude both key constraints.
	_, err := s.writer.ExecContext(t.Context(), duplicateAssistCycle, 2, "build", 2, r.ID)
	if err == nil {
		t.Fatal("two open cycles bypassed the node index")
	}
}

func closedCycleFixture(t *testing.T) (*Store, stateport.Run) {
	t.Helper()
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	cycleWriteForTest(t, s, "fixer", q)
	r = cycleWriteForTest(t, s, "observer", cycleResult(q, "failed"))
	return s, r
}

func TestAssistHistoryNotLoadedByWriter(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 1))
	// Corrupt read-projection data without violating table constraints.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET started_at='invalid timestamp' WHERE run_id=?`, r.ID)
	requireOK(t, err)
	if _, err = s.Run(t.Context(), r.ID); err == nil {
		t.Fatal("read projection ignored invalid cycle metadata")
	}
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	loaded, err := loadRun(t.Context(), tx, r.ID)
	requireOK(t, err)
	if loaded.Assistance.Count != 0 || len(loaded.Assistance.Cycles) != 0 {
		t.Fatal("writer loaded the assist history projection")
	}
}

func TestAssistObserveUnchangedAuditHead(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 1))
	head := independentHead(t, s.readers)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "observe", nil, 0
	got := cycleWriteForTest(t, s, "observer", q)
	if got.Revision != r.Revision || independentHead(t, s.readers) != head {
		t.Fatal("unchanged observe changed revision or audit head")
	}
}

func TestAssistCauseCodesAddInformation(t *testing.T) {
	s, r := assistFixture(t)
	r = cycleWriteForTest(t, s, "fixer", cycleIntent(r, "build", 1))
	for _, cause := range []string{"patch_sealed", "canceled", "hold_expired", "pod_lost"} {
		t.Run(cause, func(t *testing.T) {
			q := checkpointIntent(r, 1)
			q.Cycle.Cause = cause
			if q.Valid() {
				t.Fatal("port accepted a cause that repeats outcome or patch state")
			}
			_, err := s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause=? WHERE run_id=?`, cause, r.ID)
			if err == nil {
				t.Fatal("schema accepted a cause that repeats outcome or patch state")
			}
		})
	}
}

func TestAssistCycleSeparatesLostHoldFromReadFailure(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	offer := q
	offer.Kind, offer.Argv, offer.TimeoutS = "offer", nil, 0
	offer.Cycle = &stateport.AssistCycleChange{Operation: "offer", NativeUID: q.Cycle.NativeUID, Generation: q.Cycle.Generation}
	requireOK(t, s.Assist(t.Context(), stateport.Action{}, offer))
	requireOK(t, s.RecordHoldLoss(t.Context(), model.LiveHold{HeldNotice: model.HeldNotice{
		RunID: r.ID, NodeID: q.NodeID, PodUID: q.PodUID}, NativeUID: q.Cycle.NativeUID, LossCause: stepmodel.HoldLossPodGone}))
	err := s.Assist(t.Context(), stateport.Action{Actor: "operator"}, q)
	if code := publicerr.Classify(err).Code(); code != publicerr.Conflict {
		t.Fatal("lost hold should conflict:", err)
	}
	_, err = s.writer.ExecContext(t.Context(), "DROP INDEX assist_audit_cycle")
	requireOK(t, err)
	err = s.Assist(t.Context(), stateport.Action{Actor: "operator"}, q)
	if code := publicerr.Classify(err).Code(); code != publicerr.Unavailable {
		t.Fatal("failed hold lookup should report database access:", err)
	}
}
