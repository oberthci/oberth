package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// SaveNativeTiming commits only dirty observational rows. It creates no event,
// control revision, audit record or wake hint, including at terminal handoff.
func (s *Store) SaveNativeTiming(ctx context.Context, batch stateport.NativeTimingBatch) error {
	return s.SaveNativeTimings(ctx, []stateport.NativeTimingBatch{batch})
}

// SaveNativeTimings shares one silent commit across a bounded set of due runs.
// Each run keeps its own binding, sequence, dictionary and row limits.
func (s *Store) SaveNativeTimings(ctx context.Context, batches []stateport.NativeTimingBatch) error {
	if s.timing == nil {
		return refuse(schema, nil)
	}
	if len(batches) == 0 || len(batches) > stateport.NativeTimingBatchLimit {
		return refuse(invalid, nil)
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		changed := false
		for _, batch := range batches {
			err := writeNativeTiming(ctx, timingTransaction{Tx: tx, queries: s.timing}, batch)
			var same unchanged
			if errors.As(err, &same) {
				continue
			}
			if err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return unchanged{}
		}
		return nil
	})
}

type timingRow struct {
	run, kind, path string
	value           stepmodel.NativeTiming
	omitted         stepmodel.NativeOmissions
}

func writeStepTiming(ctx context.Context, tx timingTransaction, row timingRow, keys *int) (bool, int, error) {
	if len(row.path) > 512 {
		return false, 1, nil
	}
	previous, exists, err := readTimingRow(ctx, tx, row)
	if err != nil {
		return false, 0, err
	}
	if !exists && *keys >= stateport.NativeTimingKeys {
		return false, 1, nil
	}
	written, err := updateTimingRow(ctx, tx, row, previous)
	if written && !exists {
		*keys++
	}
	return written, 0, err
}

func writeTimingRow(ctx context.Context, tx timingTransaction, row timingRow) (bool, error) {
	previous, _, err := readTimingRow(ctx, tx, row)
	if err != nil {
		return false, err
	}
	return updateTimingRow(ctx, tx, row, previous)
}

func readTimingRow(ctx context.Context, tx timingTransaction, row timingRow) (string, bool, error) {
	var previous string
	err := tx.StmtContext(ctx, tx.queries.read).QueryRowContext(ctx, row.run, row.kind, row.path).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return previous, err == nil, databaseError(err)
}

func updateTimingRow(ctx context.Context, tx timingTransaction, row timingRow, previous string) (bool, error) {
	if previous != "" {
		var old stepmodel.NativeTiming
		if err := json.Unmarshal([]byte(previous), &old); err != nil {
			return false, refuse(corrupt, err)
		}
		if old.Process == row.value.Process && old.Sequence >= row.value.Sequence {
			return false, nil
		}
		row.value.Omitted = retainedTimingOmissions(old.Omitted, row.value.Omitted)
	}
	row.value.Omitted.Keys += row.omitted.Keys
	row.value.Omitted.Details += row.omitted.Details
	body := encode(stateport.BoundNativeTiming(row.value, row.path))
	_, err := tx.StmtContext(ctx, tx.queries.write).ExecContext(ctx, row.run, row.kind, row.path, body)
	return err == nil, databaseError(err)
}

func retainedTimingOmissions(a, b stepmodel.NativeOmissions) stepmodel.NativeOmissions {
	return stepmodel.NativeOmissions{Keys: max(a.Keys, b.Keys), Attempts: max(a.Attempts, b.Attempts), Containers: max(a.Containers, b.Containers), Causes: max(a.Causes, b.Causes), Gaps: max(a.Gaps, b.Gaps), Details: max(a.Details, b.Details), Identities: max(a.Identities, b.Identities)}
}

type timingDetailRow struct {
	run    string
	detail stateport.NativeDetail
}

func writeTimingDetail(ctx context.Context, tx *sql.Tx, row timingDetailRow, bytes *int) (bool, bool, error) {
	detail := row.detail
	if detail.Message != "" {
		detail = stateport.BoundNativeDetail(detail.Message)
	}
	if !validNativeDetail(detail) {
		return false, false, refuse(invalid, nil)
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM native_timing WHERE run_id=? AND kind='detail' AND path=?)`, row.run, detail.Digest).Scan(&exists); err != nil {
		return false, false, databaseError(err)
	}
	if exists {
		return false, false, nil
	}
	body := encode(detail)
	size := len(body) + len(detail.Digest)
	if size > stateport.NativeDetailBytes || size+*bytes > stateport.NativeDictionaryBytes {
		return false, true, nil
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO native_timing VALUES(?,'detail',?,?) ON CONFLICT(run_id,kind,path) DO NOTHING`, row.run, detail.Digest, body)
	if err != nil {
		return false, false, databaseError(err)
	}
	count, err := result.RowsAffected()
	if count > 0 {
		*bytes += size
	}
	return count > 0, false, databaseError(err)
}

// NativeTiming reads only the selected page's receipt keys, never dictionary text.
func (s *Store) NativeTiming(ctx context.Context, run string, paths []string) (map[string]stepmodel.NativeTiming, error) {
	if len(paths) == 0 {
		return map[string]stepmodel.NativeTiming{}, nil
	}
	if len(paths) > stateport.NativeTimingKeys {
		return nil, refuse(invalid, nil)
	}
	predicate, args := scopePredicate("path", paths)
	rows, err := s.readers.QueryContext(ctx, `SELECT path,value FROM native_timing WHERE run_id=? AND kind='step' AND `+predicate, append([]any{run}, args...)...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]stepmodel.NativeTiming)
	for rows.Next() {
		var path, body string
		var value stepmodel.NativeTiming
		if err := rows.Scan(&path, &body); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(body), &value); err != nil {
			return nil, refuse(corrupt, err)
		}
		out[path] = value
	}
	return out, databaseError(rows.Err())
}

func (s *Store) WorkflowTiming(ctx context.Context, run string) (stepmodel.NativeTiming, error) {
	var body string
	var value stepmodel.NativeTiming
	err := s.readers.QueryRowContext(ctx, `SELECT value FROM native_timing WHERE run_id=? AND kind='workflow' AND path=''`, run).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, databaseError(err)
	}
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		return value, refuse(corrupt, err)
	}
	return value, nil
}
