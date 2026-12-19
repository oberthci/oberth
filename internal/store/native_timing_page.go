package store

import (
	"context"
	"database/sql"
	"encoding/hex"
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
	keys := make([]string, len(paths))
	for i, path := range paths {
		keys[i] = hex.EncodeToString([]byte(path))
	}
	rows, err := s.timing.page.QueryContext(ctx, sql.Named("run", run), sql.Named("paths", encode(keys)))
	if err != nil {
		return out, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	type receipt struct{ kind, path, body string }
	var selected []receipt
	for rows.Next() {
		var row receipt
		if err := rows.Scan(&row.kind, &row.path, &row.body); err != nil {
			return out, databaseError(err)
		}
		selected = append(selected, row)
	}
	if err := rows.Err(); err != nil {
		return out, databaseError(err)
	}
	if err := rows.Close(); err != nil {
		return out, databaseError(err)
	}
	// Release the selected snapshot before decoding its bounded receipt values.
	for _, row := range selected {
		var value stepmodel.NativeTiming
		if err := json.Unmarshal([]byte(row.body), &value); err != nil {
			return out, undecodable(timingRecord, err)
		}
		if row.kind == "workflow" {
			out.Workflow = value
		} else {
			out.Steps[row.path] = value
		}
	}
	return out, nil
}
