package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// Only bounded, live observation records participate. Deadline expiry is read
// here; no heartbeat, timer, run edit or event is needed.
func (s *Store) ActiveHoldObservations(ctx context.Context, now time.Time) ([]stateport.ObservationRecord, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT value FROM observations WHERE status='working' AND deadline>? AND expires>? AND (json_extract(value,'$.Tool')='events_wait' OR (json_extract(value,'$.Tool')='run_wait' AND json_extract(value,'$.State.Until')='held')) LIMIT 1025`, now.UTC().Format(timestampFormat), now.UTC().Format(timestampFormat))
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	var out []stateport.ObservationRecord
	for rows.Next() {
		var raw string
		var v stateport.ObservationRecord
		if err = rows.Scan(&raw); err != nil {
			return nil, databaseError(err)
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, undecodable(observationRecord, err)
		}
		out = append(out, v)
	}
	if err = rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	if len(out) > 1024 {
		return nil, refuse(invalid, nil)
	}
	return out, nil
}
