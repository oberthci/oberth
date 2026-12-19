package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const nativeTimingRetention = 30 * 24 * time.Hour

// Timing is observational, independently of durable evidence and log protection.
const expiredNativeTimingSQL = `status IN ('passed','failed','cancelled')
AND json_extract(summary,'$.finished_at') NOT IN ('','0001-01-01T00:00:00Z')
AND rtrim(json_extract(summary,'$.finished_at'),'Z') < $before`

// The timing key leads; CROSS JOIN keeps that order whatever the statistics.
const nextNativeTimingRunSQL = `SELECT t.run_id,coalesce((` + expiredNativeTimingSQL + `),0)
FROM native_timing t CROSS JOIN runs r ON r.id=t.run_id
WHERE t.run_id>$after ORDER BY t.run_id LIMIT 1`

func (s *Store) nativeTimingCutoff() string {
	return strings.TrimSuffix(s.options.Clock().Add(-nativeTimingRetention).UTC().Format(time.RFC3339Nano), "Z")
}

// RetainNativeTiming expires receipts 30 days after terminal completion. Seek
// one run at a time using the existing primary key; each writer batch deletes
// at most 512 rows and rechecks expiry without decoding receipt bodies.
func (s *Store) RetainNativeTiming(ctx context.Context) error {
	before := s.nativeTimingCutoff()
	var after string
	for {
		var id string
		var expired bool
		err := s.readers.QueryRowContext(ctx, nextNativeTimingRunSQL, sql.Named("after", after), sql.Named("before", before)).Scan(&id, &expired)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return databaseError(err)
		}
		after = id
		if !expired {
			continue
		}
		for {
			count, err := s.pruneNativeTiming(ctx, id, before)
			if err != nil {
				return err
			}
			if err := maintenanceYield(ctx); err != nil {
				return err
			}
			if count < 512 {
				break
			}
		}
	}
}

func (s *Store) pruneNativeTiming(ctx context.Context, id, before string) (int64, error) {
	var count int64
	err := s.observe(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM native_timing WHERE run_id=$run
AND (kind,path) IN (SELECT kind,path FROM native_timing WHERE run_id=$run LIMIT 512)
AND EXISTS(SELECT 1 FROM runs WHERE id=$run AND `+expiredNativeTimingSQL+`)`, sql.Named("run", id), sql.Named("before", before))
		if err != nil {
			return databaseError(err)
		}
		count, err = result.RowsAffected()
		if err == nil && count == 0 {
			return unchanged{}
		}
		return databaseError(err)
	})
	return count, err
}
