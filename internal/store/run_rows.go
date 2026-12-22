package store

import (
	"cmp"
	"container/list"
	"context"
	"crypto/sha256"
	"database/sql"
	"reflect"
	"slices"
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
	// JSONB and TEXT can project different reasons from identical bytes.
	admissionType string
	release       bool
	// List summaries cannot supply full history's steps or detail cursor.
	list bool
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

// Broad, unfiltered first pages share row facts. Paging and narrowed generic
// selections use one projection. Current-branch winners use the same row cache.
func reuseRunFirstPage(f stateport.RunFilter) bool {
	if len(f.Repositories) == 1 {
		return false
	}
	f.Repositories = nil
	f.Limit = 0
	return reflect.DeepEqual(f, stateport.RunFilter{})
}

func (c *runRowCache) empty() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.values) == 0
}

func (s *Store) readRunListRows(ctx context.Context, tx *sql.Tx, page string, args []any) ([]stateport.Run, int, error) {
	return s.readRunPageRows(ctx, tx, runRowRead{query: page, args: args, list: true})
}

type runRowRead struct {
	query      string
	args       []any
	list       bool
	repository bool
}

// A cold first page projects and seeds in one statement. Warm pages validate
// raw inputs; only changed rows need a projection, with no second parsing pass.
func (s *Store) readRunPageRows(ctx context.Context, tx *sql.Tx, read runRowRead) ([]stateport.Run, int, error) {
	projection := runHistoryInputQuery
	if read.repository {
		projection = func(page string) string {
			return runRepositoryHistoryQuery(page, true)
		}
	}
	if read.list {
		projection = func(page string) string { return runListHistoryQuery(page, true) }
	}
	if s.runRows.empty() {
		if read.repository {
			sequences, err := readRunPageSequences(ctx, tx, read)
			if err != nil {
				return nil, 0, err
			}
			if len(sequences) == 0 {
				return []stateport.Run{}, 128, nil
			}
			read.query, read.args = runRowSequencePage, []any{encode(sequences)}
		}
		rows, size, err := s.readCachedHistory(ctx, tx, runRowRead{query: projection(read.query), args: read.args, list: read.list})
		// Sort the compact projection instead of sorting raw admissions in SQLite.
		slices.SortFunc(rows, func(a, b stateport.Run) int { return cmp.Compare(b.Sequence, a.Sequence) })
		return rows, size, err
	}
	query := `WITH page AS MATERIALIZED (` + read.query + `) SELECT ` + historyPayloadColumns + `,oberth_run_input_hash(runs.admission),status,typeof(runs.admission) FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence ORDER BY runs.sequence DESC`
	rows, err := tx.QueryContext(ctx, query, read.args...)
	if err != nil {
		return nil, 0, databaseError(err)
	}
	result, err := s.readRunRowInputs(rows, read.list)
	if err != nil {
		return nil, 0, err
	}
	if len(result.missing) == 0 {
		return result.rows, result.size, nil
	}
	changed, n, err := s.readCachedHistory(ctx, tx, runRowRead{
		query: projection(runRowSequencePage), args: []any{encode(result.missing)}, list: read.list,
	})
	if err != nil {
		return nil, 0, err
	}
	for _, r := range changed {
		result.rows[result.positions[r.Sequence]] = r
	}
	return result.rows, result.size + n - 128, nil
}

// Share the export facts between runs with identical bindings in this snapshot.
// The first main export already proves that its payload exists. Check each
// other digest once and decline retention for malformed bindings.
func runHistoryExportFacts(bindings string) string {
	const main = `SELECT jsonb_array(facts.digest,` + runListExportDefaultRef + `)
 FROM jsonb_each(body) AS binding JOIN payload_list_refs AS facts ON facts.digest=` + runBindingExportDigest + runMainExportFilter
	return `, binding_sets AS (
SELECT DISTINCT ` + bindings + ` AS body FROM admitted AS runs
), main_exports AS MATERIALIZED (
SELECT body,(` + main + `) AS main FROM binding_sets
), export_facts AS MATERIALIZED (
SELECT body,main,NOT EXISTS (SELECT 1 FROM (
 SELECT DISTINCT binding.type<>'object' AS malformed,
 CASE WHEN binding.type='object' THEN CAST(` + runBindingExportDigest + ` AS TEXT) END AS digest
 FROM jsonb_each(body) AS binding
 ) AS refs WHERE malformed OR (digest IS NOT NULL AND digest IS NOT json_extract(main,'$[0]')
 AND NOT EXISTS (SELECT 1 FROM payload_list_refs WHERE payload_list_refs.digest=refs.digest))) AS complete FROM main_exports)`
}

func runHistoryInputQuery(page string) string {
	return runHistoryColumns(page, "", true, runDefaultBranch)
}

func (s *Store) readCachedHistory(ctx context.Context, tx *sql.Tx, read runRowRead) ([]stateport.Run, int, error) {
	rows, err := tx.QueryContext(ctx, read.query, read.args...)
	if err != nil {
		return nil, 0, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]stateport.Run, 0)
	size := 128
	for rows.Next() {
		var summary, admissionHash []byte
		var status, admissionType string
		var cacheable bool
		r, n, data, err := scanHistoryFields(rows, &admissionType, &summary, &admissionHash, &status, &cacheable)
		if err != nil {
			return nil, 0, err
		}
		result = append(result, r)
		size += n
		if cacheable {
			key := runRowKey{sequence: r.Sequence, revision: r.Revision, repository: r.RepositoryID, counts: r.LogicalStepCounts, status: status, release: r.Release, admissionType: admissionType,
				summary: sha256.Sum256(summary), origin: sha256.Sum256([]byte(data.origin)), admission: [sha256.Size]byte(admissionHash), list: read.list}
			s.runRows.retain(key, r, n)
		}
	}
	return result, size, databaseError(rows.Err())
}

type runRowPage struct {
	rows      []stateport.Run
	positions map[int64]int
	missing   []int64
	size      int
}

func (s *Store) readRunRowInputs(rows *sql.Rows, list bool) (runRowPage, error) {
	result := runRowPage{rows: make([]stateport.Run, 0), positions: make(map[int64]int), size: 128}
	var err error
	for rows.Next() {
		key := runRowKey{list: list}
		var summary, origin, admission sql.RawBytes
		err = rows.Scan(&key.repository, &key.sequence, &key.revision, &summary, &origin, &key.release, &key.counts.Total, &key.counts.Exact, &key.counts.Pending, &key.counts.Queued, &key.counts.Running, &key.counts.Passed, &key.counts.Failed, &key.counts.Skipped, &key.counts.Unknown, &admission, &key.status, &key.admissionType)
		if err != nil {
			break
		}
		key.summary = sha256.Sum256(summary)
		key.origin = sha256.Sum256(origin)
		key.admission = [sha256.Size]byte(admission)
		r, n, ok := s.runRows.load(key)
		if ok {
			result.size += n
		} else {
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

// Selecting IDs separately keeps the retained projection independent of the
// branch-selection SQL tree. Both statements use the same read snapshot.
const runRowSequencePage = `SELECT value AS page_sequence FROM json_each(?)`

func readRunPageSequences(ctx context.Context, tx *sql.Tx, read runRowRead) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, read.query, read.args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	sequences := make([]int64, 0)
	var sequence int64
	for rows.Next() {
		if err := rows.Scan(&sequence); err != nil {
			return nil, databaseError(err)
		}
		sequences = append(sequences, sequence)
	}
	return sequences, databaseError(rows.Err())
}
