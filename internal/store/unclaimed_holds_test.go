package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestUnclaimedHoldsSeeksExactNativeGenerations(t *testing.T) {
	s, r := assistFixture(t)
	claimed := cycleIntent(r, "build", 1)
	r = cycleWriteForTest(t, s, "fixer", claimed)
	pending := cycleIntent(r, "build", 1)
	pending.NodeID, pending.PodUID, pending.Category = "sibling", "other-pod", "other"
	pending.Argv, pending.TimeoutS, pending.Cycle.Operation = nil, 0, "abandon"
	r = cycleWriteForTest(t, s, "operator", pending)

	offers := []model.HeldNotice{
		{RunID: r.ID, Step: claimed.Step, NodeID: claimed.NodeID, PodUID: claimed.PodUID, Generation: 1},
		{RunID: r.ID, Step: claimed.Step, NodeID: claimed.NodeID, PodUID: claimed.PodUID, Generation: 2},
		{RunID: r.ID, Step: pending.Step, NodeID: pending.NodeID, PodUID: pending.PodUID, Generation: 1},
	}
	got, err := s.UnclaimedHolds(t.Context(), r.ID, r.Origin.NativeUID(), offers)
	requireOK(t, err)
	if !slices.Equal(got, []int{1}) {
		t.Fatalf("unclaimed generations: %v", got)
	}
	verifyUnclaimedHoldsPlan(t, s, r.ID, r.Origin.NativeUID())
}

func verifyUnclaimedHoldsPlan(t *testing.T, s *Store, run, uid string) {
	t.Helper()
	ctx := t.Context()
	rows, err := s.readers.QueryContext(ctx, "EXPLAIN QUERY PLAN "+unclaimedHoldsSQL, "[]", run, uid, run, uid)
	requireOK(t, err)
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
		plan.WriteString(detail + "\n")
	}
	requireOK(t, rows.Err())
	for _, seek := range []string{"SEARCH c", "hold_generation=?", "SEARCH audit USING INDEX assist_audit_cycle", "SEARCH events", "dedupe=?"} {
		if !strings.Contains(plan.String(), seek) {
			t.Fatalf("expected %q in query plan:\n%s", seek, plan.String())
		}
	}
	t.Log(plan.String())
}
