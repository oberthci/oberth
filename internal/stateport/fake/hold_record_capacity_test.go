package fake

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldRecordStreamsBusyGeneration(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return at })
	q := stateport.HoldAction{RunID: "run", NodeID: "node", PodUID: "pod", Cycle: &stateport.AssistCycleChange{NativeUID: "native", Generation: 1, Operation: "exec"}}
	for i := range 4097 {
		f.data.appendAudit(model.AuditAction{Actor: "repairer", Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(q.Audit(""))})
		if i >= 4095 {
			record, err := f.HoldRecord(t.Context(), q)
			if err != nil || record.ExecCount != i+1 {
				t.Fatal(record, err)
			}
		}
	}
	q.Cycle.Generation++
	record, err := f.HoldRecord(t.Context(), q)
	if err != nil || record.ExecCount != 0 {
		t.Fatal("generation leaked", record, err)
	}
}
