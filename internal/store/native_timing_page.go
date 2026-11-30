package store

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RunTiming reads the workflow and selected step receipts in one snapshot.
// Dictionary rows and steps outside the requested page are never decoded.
func (s *Store) RunTiming(ctx context.Context, run string, paths []string) (stateport.NativeTimingBatch, error) {
	out := stateport.NativeTimingBatch{RunID: run, Steps: map[string]stepmodel.NativeTiming{}}
	if len(paths) > stateport.NativeTimingKeys {
		return out, refuse(invalid, nil)
	}
	predicate, args := scopePredicate("path", append([]string{}, paths...))
	query := `SELECT kind,path,value FROM native_timing WHERE run_id=? AND kind='workflow' AND path=''
UNION ALL SELECT kind,path,value FROM native_timing WHERE run_id=? AND kind='step' AND ` + predicate
	rows, err := s.readers.QueryContext(ctx, query, append([]any{run, run}, args...)...)
	if err != nil {
		return out, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind, path, body string
		var value stepmodel.NativeTiming
		if err := rows.Scan(&kind, &path, &body); err != nil {
			return out, databaseError(err)
		}
		if err := json.Unmarshal([]byte(body), &value); err != nil {
			return out, refuse(corrupt, err)
		}
		if kind == "workflow" {
			out.Workflow = value
		} else {
			out.Steps[path] = value
		}
	}
	return out, databaseError(rows.Err())
}
