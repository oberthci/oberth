package store

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestHoldGapsDurableGenerationFacts(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "claim"
	q.HeldSince = s.options.Clock().UTC().Add(-10 * time.Minute)
	q.OfferedAt = s.options.Clock().UTC()
	q.OpenBy = q.OfferedAt.Add(5 * time.Minute)
	cycleWriteForTest(t, s, "opener", q)
	q.Argv, q.TimeoutS, q.Cycle.Operation = []string{"diagnose"}, 60, "exec"
	for range 3 {
		cycleWriteForTest(t, s, "repairer", q)
	}
	refusal := stateport.HoldRefusal{RunID: r.ID, Step: q.Step, NodeID: q.NodeID, PodUID: q.PodUID, Generation: 1, NativeUID: q.Cycle.NativeUID, Reason: "native deadline too soon"}
	requireOK(t, s.RefuseHold(t.Context(), stateport.Action{Actor: "repairer"}, refusal))
	q.Argv, q.TimeoutS, q.Cycle.Operation = nil, 0, "resume"
	cycleWriteForTest(t, s, "resumer", q)
	path, options := s.path, s.options
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), path, options)
	requireOK(t, err)
	defer reopened.Close()
	record, err := reopened.HoldRecord(t.Context(), q)
	requireOK(t, err)
	if record.ExecCount != 3 || record.ResumedBy != "resumer" || record.ResumedAt == nil || len(record.Refusals) != 1 || record.Refusals[0].Actor != "repairer" {
		t.Fatal(record)
	}
	assertHoldClock(t, record.HeldNotice, q)
	q.Cycle.Generation = 2
	record, err = reopened.HoldRecord(t.Context(), q)
	requireOK(t, err)
	if record.ExecCount != 0 || record.ResumedAt != nil || len(record.Refusals) != 0 {
		t.Fatal("crossed generations", record)
	}
}

func assertHoldClock(t *testing.T, got model.HeldNotice, want stateport.HoldAction) {
	t.Helper()
	if !got.HeldSince.Equal(want.HeldSince) || !got.OfferedAt.Equal(want.OfferedAt) || !got.OpenBy.Equal(want.OpenBy) {
		t.Fatal("durable hold clocks changed", got, want.HeldSince, want.OfferedAt, want.OpenBy)
	}
}
