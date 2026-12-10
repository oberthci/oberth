package store

import (
	"database/sql"
	"encoding/json"
	"runtime"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestCancelIrrelevantHistoryAllocationBound(t *testing.T) {
	var small uint64
	for _, count := range []int{64, 4096} {
		s, r := assistFixture(t)
		requireOK(t, s.Assist(t.Context(), stateport.Action{}, offerIntent(r)))
		q := cycleIntent(r, "build", 1)
		r = cycleWriteForTest(t, s, "operator", q)
		requireOK(t, s.observe(t.Context(), func(tx *sql.Tx) error {
			for range count {
				if err := s.appendAudit(t.Context(), tx, mutation{"operator", "run.assist", "run", r.ID, q.Audit("inspection")}); err != nil {
					return err
				}
			}
			return nil
		}))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		obligation, err := s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		runtime.ReadMemStats(&after)
		requireOK(t, err)
		allocated := after.TotalAlloc - before.TotalAlloc
		t.Logf("historical execs=%d cancel allocated=%d bytes", count, allocated)
		if count == 64 {
			small = allocated
		} else if allocated > small+512*1024 {
			t.Errorf("unrelated history grew cancellation allocations: small=%d long=%d", small, allocated)
		}
		var raw string
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE resource_id=? AND action='run.cancel' ORDER BY id DESC LIMIT 1`, r.ID).Scan(&raw))
		var details struct {
			HoldsOpen int `json:"holds_open"`
		}
		requireOK(t, json.Unmarshal([]byte(raw), &details))
		if details.HoldsOpen != 1 || obligation.Value != stateport.ObligationStop || obligation.Actor != "operator" {
			t.Fatal("history changed open-hold snapshot or cancellation obligation", raw, obligation)
		}
	}
}
