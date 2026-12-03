package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestIdenticalExecAuditReceiptsSurviveStorage(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) { checkStoredExecReceipts(t, legacy) })
	}
}

func checkStoredExecReceipts(t *testing.T, legacy bool) {
	t.Helper()
	s, r := assistFixture(t)
	var intents []stateport.HoldAction
	var ids []int64
	for i := range 2 {
		q := cycleIntent(r, "build", 1)
		q.Argv = []string{"repair"}
		if !legacy {
			q.Cycle.ExecID = fmt.Sprintf("dispatch-%d", i)
		}
		r = cycleWriteForTest(t, s, "operator", q)
		intents = append(intents, q)
		var id int64
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT max(id) FROM audit WHERE resource_id=? AND action='run.assist'`, r.ID).Scan(&id))
		ids = append(ids, id)
	}
	for i := 1; i >= 0; i-- {
		q := intents[i]
		q.Revision, q.Argv, q.TimeoutS = r.Revision, nil, 0
		q.Cycle = &stateport.AssistCycleChange{Operation: "checkpoint", NativeUID: r.Origin.NativeUID(), Generation: 1, ExecID: q.Cycle.ExecID, ExecSHA256: intents[i].Audit("").ArgvSHA256, Exit: new(7 * i)}
		r = cycleWriteForTest(t, s, "operator", q)
	}
	_, banner, err := s.AssistBanner(t.Context(), intents[0])
	requireOK(t, err)
	for i, id := range ids {
		want := fmt.Sprint(7 * i)
		if legacy {
			want = "unknown"
		}
		if !strings.Contains(banner, fmt.Sprintf("audit %d] -> exit %s\n", id, want)) {
			t.Fatal("stored receipt assigned to a different dispatch", banner)
		}
	}
}
