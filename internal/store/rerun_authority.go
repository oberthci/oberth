package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/stateport"
)

// The original receive retains the actor's admin bit at acceptance. Looking up
// today's actor or grants would let later authority changes reset the tag's cap.
func readRerunAuthority(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	var body []byte
	err := tx.QueryRowContext(ctx, `SELECT r.binding FROM receives r
JOIN receive_runs rr ON rr.receive_id=r.id WHERE rr.run_id=?`, r.ID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return databaseError(err)
	}
	var binding receiveBinding
	if err := json.Unmarshal(body, &binding); err != nil {
		return undecodable(receiveRecord, err)
	}
	for _, run := range binding.Runs {
		if run.RunID == r.ID && run.RerunOf == r.Origin.RerunOf && run.Request.Actor.Identity == r.Origin.Actor {
			r.RerunAdmin = new(run.Request.Actor.Admin)
			return nil
		}
	}
	return nil
}
