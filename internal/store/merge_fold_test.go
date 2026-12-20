package store

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestExecRefusalsKeepEvidenceAndCountOncePerMinute(t *testing.T) {
	s, r := assistFixture(t)
	a := stateport.Action{Actor: "operator"}
	intent := cycleIntent(r, "build", 1)
	head := independentHead(t, s.readers)
	q := stateport.HoldRefusal{
		RunID: r.ID, Step: intent.Step, Reason: "source inspection is still running",
		NodeID: intent.NodeID, PodUID: intent.PodUID, NativeUID: intent.Cycle.NativeUID, Generation: 1,
	}
	for _, id := range []string{"inspect-1", "inspect-1", "inspect-2", "inspect-3"} {
		q.ExecID = id
		requireOK(t, s.RefuseHold(t.Context(), a, q))
	}
	rows, err := s.readers.QueryContext(t.Context(), `SELECT details FROM audit WHERE id>? ORDER BY id`, head.ID)
	requireOK(t, err)
	defer rows.Close()
	var record model.HoldRecord
	count := 0
	for rows.Next() {
		var raw string
		var audit stateport.HoldAudit
		requireOK(t, rows.Scan(&raw))
		requireOK(t, json.Unmarshal([]byte(raw), &audit))
		stateport.ObserveHoldRecord(&record, audit, s.options.Clock(), a.Actor)
		count++
	}
	requireOK(t, rows.Err())
	if count != 3 || record.RefusalCount != 1 {
		t.Fatal("rows", count, "counted refusals", record.RefusalCount)
	}
}
