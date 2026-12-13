package store

import (
	"container/list"
	"context"
	"crypto/sha256"
	"database/sql"
	"reflect"
	"sync"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A control revision alone misses native progress. Fingerprint every mutable
// projection input too, inside the page's read transaction. No scope or public
// response enters this cache. Shared export payloads are immutable in SQLite.
type runRowKey struct {
	sequence, revision, repository int64
	summary, origin, admission     [32]byte
	counts                         stepmodel.LogicalStepCounts
	status                         string
	release, present               bool
}

type runRowValue struct {
	key             runRowKey
	run             stateport.Run
	size, projected int
}

type runRowCache struct {
	mu     sync.Mutex
	values map[runRowKey]*list.Element
	order  list.List
	bytes  int
}

const runRowEntries = 512

func (c *runRowCache) load(key runRowKey) (stateport.Run, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.values[key]; e != nil {
		c.order.MoveToFront(e)
		v := e.Value.(runRowValue)
		return v.run.Clone(), v.projected, true
	}
	return stateport.Run{}, 0, false
}

func (c *runRowCache) retain(key runRowKey, r stateport.Run, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	projected := size
	// Include the key and list/map overhead as well as scanHistory's estimate.
	size += int(reflect.TypeFor[stateport.Run]().Size()) + 2*int(reflect.TypeFor[runRowKey]().Size()) + 128
	if size > generationReadBytes {
		return
	}
	if c.values == nil {
		c.values = make(map[runRowKey]*list.Element)
	}
	if c.values[key] != nil {
		return
	}
	for len(c.values) >= runRowEntries || c.bytes+size > generationReadBytes {
		e := c.order.Back()
		v := e.Value.(runRowValue)
		delete(c.values, v.key)
		c.bytes -= v.size
		c.order.Remove(e)
	}
	c.values[key] = c.order.PushFront(runRowValue{key: key, run: r.Clone(), size: size, projected: projected})
	c.bytes += size
}

// Read raw inputs without parsing admissions or constructing materialized JSONB
// bodies. Only changed rows pass through the existing history projection.
func (s *Store) readRunRows(ctx context.Context, tx *sql.Tx, page string, args []any) ([]stateport.Run, int, error) {
	query := `WITH page AS MATERIALIZED (` + page + `) SELECT ` + historyPayloadColumns + `,admission,status,admission IS NOT NULL FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence ORDER BY runs.sequence DESC`
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, databaseError(err)
	}
	result, err := s.readRunRowInputs(rows)
	if err != nil {
		return nil, 0, err
	}
	if len(result.missing) == 0 {
		return result.rows, result.size, nil
	}
	available, err := cacheableRunRows(ctx, tx, result.missing)
	if err != nil {
		return nil, 0, err
	}
	rows, err = tx.QueryContext(ctx, runHistoryQuery(`SELECT value AS page_sequence FROM json_each(?)`, false), encode(result.missing))
	if err != nil {
		return nil, 0, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		r, n, e := scanHistory(rows)
		if e != nil {
			return nil, 0, e
		}
		result.rows[result.positions[r.Sequence]] = r
		result.size += n
		// Every referenced export must already be immutable, including bindings
		// preceding the one which supplied the displayed default branch.
		if available[r.Sequence] {
			s.runRows.retain(result.keys[r.Sequence], r, n)
		}
	}
	return result.rows, result.size, databaseError(rows.Err())
}

type runRowPage struct {
	rows      []stateport.Run
	keys      map[int64]runRowKey
	positions map[int64]int
	missing   []int64
	size      int
}

func (s *Store) readRunRowInputs(rows *sql.Rows) (runRowPage, error) {
	result := runRowPage{rows: make([]stateport.Run, 0), keys: make(map[int64]runRowKey), positions: make(map[int64]int), size: 128}
	var err error
	for rows.Next() {
		var key runRowKey
		var summary, origin, admission sql.RawBytes
		err = rows.Scan(&key.repository, &key.sequence, &key.revision, &summary, &origin, &key.release, &key.counts.Total, &key.counts.Exact, &key.counts.Pending, &key.counts.Queued, &key.counts.Running, &key.counts.Passed, &key.counts.Failed, &key.counts.Skipped, &key.counts.Unknown, &admission, &key.status, &key.present)
		if err != nil {
			break
		}
		key.summary = sha256.Sum256(summary)
		key.origin = sha256.Sum256(origin)
		key.admission = sha256.Sum256(admission)
		r, n, ok := s.runRows.load(key)
		if ok {
			result.size += n
		} else {
			result.keys[key.sequence] = key
			result.positions[key.sequence] = len(result.rows)
			result.missing = append(result.missing, key.sequence)
		}
		result.rows = append(result.rows, r)
	}
	if err == nil {
		err = rows.Err()
	}
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	return result, databaseError(err)
}

// A later payload insertion cannot change a retained projection: every named
// export is already present and SQLite forbids updates and deletions. Use the
// same SQLite paths as the projection, including its duplicate-key semantics.
func cacheableRunRows(ctx context.Context, tx *sql.Tx, sequences []int64) (map[int64]bool, error) {
	query := `SELECT runs.sequence FROM runs
 WHERE runs.sequence IN (SELECT value FROM json_each(?))
 AND (runs.admission IS NULL OR json_valid(runs.admission))
 AND NOT EXISTS (SELECT 1 FROM json_each(` + runAdviceBindings + `) AS binding
 WHERE json_extract(binding.value,'$.export."$payload"') IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM payloads WHERE payloads.digest=json_extract(binding.value,'$.export."$payload"')))`
	rows, err := tx.QueryContext(ctx, query, encode(sequences))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	result := make(map[int64]bool)
	for rows.Next() {
		var sequence int64
		if err := rows.Scan(&sequence); err != nil {
			return nil, databaseError(err)
		}
		result[sequence] = true
	}
	return result, databaseError(rows.Err())
}
