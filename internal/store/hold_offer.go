package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/oberthci/oberth/internal/stateport"
)

// A receipt only appends metadata. Run control, evidence and cycles stay frozen.
func (s *Store) holdOffer(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	q := w.q
	if w.run.Origin.NativeUID() != q.Cycle.NativeUID {
		return refuse(conflict, nil)
	}
	recorded, err := holdOfferRecorded(ctx, tx, q)
	if err != nil {
		return err
	}
	if recorded {
		return unchanged{}
	}
	return nil
}

// The same indexed check serves polling reads and the serialized write recheck.
func holdOfferRecorded(ctx context.Context, db protocolReader, q stateport.HoldAction) (bool, error) {
	outcome, err := holdOfferOutcome(ctx, db, q)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && stateport.HoldOfferRecorded(outcome, q.Cycle.Outcome), databaseError(err)
}

func holdOfferOutcome(ctx context.Context, db protocolReader, q stateport.HoldAction) (string, error) {
	var outcome string
	err := db.QueryRowContext(ctx, `SELECT coalesce(json_extract(details,'$.Cycle.Outcome'),'') FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=?
 AND json_extract(details,'$.Kind')='offer' ORDER BY id DESC LIMIT 1`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID).Scan(&outcome)
	return outcome, err
}
