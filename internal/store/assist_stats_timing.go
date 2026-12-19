package store

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Read existing container receipts inside the stats snapshot and its evidence
// budgets. Other runs, steps and diagnostic dictionary rows are never decoded.
func (r *statsRead) resumeTiming(ctx context.Context, f *stateport.AssistStatsRun) error {
	if !f.Run.Origin.Resumed() || len(f.Run.Steps) == 0 {
		return nil
	}
	paths := make([]string, len(f.Run.Steps))
	indices := make(map[string]int, len(paths))
	for i := range f.Run.Steps {
		paths[i] = f.Run.Steps[i].Path
		indices[paths[i]] = i
		f.Run.Steps[i].Timing = nil
	}
	value := "json_object('path',path,'timing',json(value))"
	query := "SELECT " + statsPayload(value) + " FROM native_timing WHERE run_id=? AND kind='step' AND path IN (SELECT value FROM json_each(?)) ORDER BY path LIMIT ?"
	return r.rows(ctx, query, []any{f.Run.ID, encode(paths), stateport.AssistStatsRowCap + 1}, func(raw string) error {
		var row struct {
			Path   string
			Timing stepmodel.NativeTiming
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return undecodable(timingRecord, err)
		}
		f.Run.Steps[indices[row.Path]].Timing = &row.Timing
		return nil
	})
}
