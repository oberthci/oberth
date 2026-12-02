package store

import (
	"context"
	"database/sql"
)

// Freeze recoverable history once during upgrade, before any public reads.
// The sequence cursor bounds memory and visits each run once; fact lookups use
// existing run, cycle, event and node identity indexes.
func migrateAssistanceExclusions(ctx context.Context, tx *sql.Tx) error {
	var after int64
	for {
		rows, err := tx.QueryContext(ctx, `SELECT sequence,id FROM runs WHERE sequence>? AND
 (json_extract(origin,'$.assisted')=1 OR json_extract(origin,'$.hold_excluded')=1 OR coalesce(json_extract(origin,'$.resumed_from'),'')<>'')
 AND coalesce(json_extract(origin,'$.assistance_exclusion.reason'),'')='' ORDER BY sequence LIMIT 128`, after)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&after, &id); err != nil {
				_ = rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
		if err != nil || len(ids) == 0 {
			return err
		}
		for _, id := range ids {
			r, err := readRun(ctx, tx, id, true)
			if err != nil {
				return err
			}
			if err := markArmedFailure(ctx, tx, &r); err != nil {
				return err
			}
			// Preserve all attribution, evidence flags, revisions and unknown JSON.
			if _, err := tx.ExecContext(ctx, `UPDATE runs SET origin=json_set(origin,'$.assistance_exclusion',json(?)) WHERE id=?`, encode(r.Origin.AssistanceExclusion), id); err != nil {
				return err
			}
		}
	}
}
