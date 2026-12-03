package store

import (
	"context"
	"database/sql"
)

// Protection admission and purge intent use the same writer transaction. Resume
// needs physical bytes; publication may use retained facts after completed purge.
func archiveAvailable(ctx context.Context, tx *sql.Tx, id string, needsLogs bool) error {
	if id == "" {
		return nil
	}
	known, fenced, trimmed, err := archiveDependencies(ctx, tx, id, needsLogs)
	if err != nil {
		return err
	}
	if fenced && trimmed {
		return refuse(logBodyTrimmed, nil)
	}
	if !known || fenced {
		return refuse(purgeProtected, nil)
	}
	return nil
}

func archiveDependencies(ctx context.Context, tx *sql.Tx, id string, needsLogs bool) (bool, bool, bool, error) {
	var nodes, known, links int
	var fenced, trimmed bool
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE chain(id) AS (
SELECT ? UNION SELECT json_extract(r.origin,'$.resumed_from') FROM runs r JOIN chain c ON r.id=c.id
WHERE COALESCE(json_extract(r.origin,'$.resumed_from'),'')<>'')
SELECT count(*),count(r.id),COALESCE(sum(COALESCE(json_extract(r.origin,'$.resumed_from'),'')<>''),0),
COALESCE(max((r.archive_trimmed<>0 OR p.run_id IS NOT NULL) AND (coalesce(p.completed,0)=0 OR ?)),0),
COALESCE(max(r.archive_trimmed<>0),0)
FROM chain c LEFT JOIN runs r ON r.id=c.id LEFT JOIN purge p ON p.run_id=c.id`, id, needsLogs).Scan(&nodes, &known, &links, &fenced, &trimmed)
	return nodes == known && links < nodes, fenced, trimmed, databaseError(err)
}
