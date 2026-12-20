package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkCommitDispatch(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	r := w.run
	// Read receipt, supersession and stop facts under the same writer fence
	// that publishes the fix SHA and its checkpoint link.
	heads, err := lastReceivedHeads(ctx, tx, stateport.ReceivedRef{Repo: r.Repo, Ref: r.Ref, ObjectSHA: w.q.Cycle.FixSHA})
	if err != nil {
		return err
	}
	if len(heads) == 0 {
		return publicerr.New(publicerr.InvalidTransition, "fix has no delivered push", "Check the latest parked push before resuming the hold.", nil)
	}
	var superseded, stopping bool
	err = tx.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM runs WHERE repo_id=? AND ref=? AND sequence>?),
 EXISTS(SELECT 1 FROM obligations WHERE run_id=? AND kind='stop' AND value IN (?,?))`,
		r.RepositoryID, r.Ref, r.Sequence, r.ID, stateport.ObligationStop, stateport.ObligationTerminate).Scan(&superseded, &stopping)
	if err != nil {
		return databaseError(err)
	}
	if superseded || stopping {
		return publicerr.New(publicerr.InvalidTransition, "run cannot resume", "Check the current run and hold before resuming.", nil)
	}
	return nil
}
