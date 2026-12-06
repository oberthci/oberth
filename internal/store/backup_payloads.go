package store

import (
	"context"
	"database/sql"
)

// Scheduled admissions are essential owners of shared payloads. Traverse only
// the existing codec's contract fields, never arbitrary authored JSON keys.
func visitSchedulePayloads(ctx context.Context, tx *sql.Tx, visit func(string, []byte) error) error {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM schedule_admissions`)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return databaseError(err)
		}
		codec := payloadCodec{ctx: ctx, tx: tx, reference: visit}
		if _, err := codec.json(body, "admission"); err != nil {
			return err
		}
	}
	return databaseError(rows.Err())
}

func (b tableBackup) payloads(ctx context.Context) error {
	return visitSchedulePayloads(ctx, b.source, func(digest string, value []byte) error {
		_, err := b.target.ExecContext(ctx, `INSERT INTO payloads VALUES(?,?) ON CONFLICT(digest) DO NOTHING`, digest, value)
		if err != nil {
			return databaseError(err)
		}
		return b.progress(ctx)
	})
}

func verifyEssentialPayloads(ctx context.Context, tx *sql.Tx) (bool, error) {
	retained := map[string]bool{}
	if err := visitSchedulePayloads(ctx, tx, func(digest string, _ []byte) error { retained[digest] = true; return nil }); err != nil {
		return false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT digest FROM payloads`)
	if err != nil {
		return false, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return false, databaseError(err)
		}
		if !retained[digest] {
			return false, nil
		}
	}
	return true, databaseError(rows.Err())
}
