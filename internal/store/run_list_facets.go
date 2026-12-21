package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

type runListRead struct {
	filter     stateport.RunListFilter
	holdSince  *time.Time
	observe    func(stateport.Run) bool
	generation uint64
	cursor     int64
}

func (s *Store) ReadRunList(ctx context.Context, f stateport.RunListFilter, holdSince *time.Time, held func(stateport.Run) bool) (stateport.RunListPage, error) {
	if err := validateRunFilter(f.RunFilter); err != nil {
		return stateport.RunListPage{}, err
	}
	if !stateport.ValidRunListView(f.View) {
		return stateport.RunListPage{}, refuse(invalid, nil)
	}
	if err := s.refreshReadGeneration(ctx); err != nil {
		return stateport.RunListPage{}, err
	}
	generation := s.eventGeneration.Load()
	read := runListRead{filter: f, holdSince: holdSince, observe: held, generation: generation}
	page, err := s.readRunList(ctx, read)
	if err != nil {
		return page, err
	}
	if err := s.refreshReadGeneration(ctx); err != nil {
		return stateport.RunListPage{}, err
	}
	if s.eventGeneration.Load() != generation {
		// A commit can land between observing the generation and opening
		// the read transaction. Under churn, use one pinned SQLite snapshot.
		read.generation = 0
		return s.readRunList(ctx, read)
	}
	return page, nil
}

func (s *Store) readRunList(ctx context.Context, read runListRead) (stateport.RunListPage, error) {
	f, holdSince, held, generation := read.filter, read.holdSince, read.observe, read.generation
	// Hold observers use the ordinary read pool.
	tx, err := s.auditReaders.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return stateport.RunListPage{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	cursor, err := listRunCursor(ctx, tx, f)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	if read.aggregatable() {
		read.cursor = cursor
		return s.aggregateRunList(ctx, tx, read)
	}
	candidates, err := s.runListCandidates(ctx, tx, f.RunFilter, generation)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	matches, err := readRunListText(ctx, tx, f, candidates)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	seqs, page := f.SelectRunList(candidates, cursor, matches, stateport.RunListHoldObserver(holdSince, held))
	if len(seqs) == 0 {
		return page, nil
	}
	page.Runs, err = s.runListRows(ctx, tx, listRunSelection(f, seqs), generation)
	if err != nil {
		return page, err
	}
	markPatchedPasses(page.Runs, candidates)
	return page, nil
}

func markPatchedPasses(rows []stateport.Run, candidates []stateport.RunListCandidate) {
	at := 0
	for i := range rows {
		for at < len(candidates) && candidates[at].Sequence > rows[i].Sequence {
			at++
		}
		if at < len(candidates) && candidates[at].Sequence == rows[i].Sequence {
			rows[i].Patched = candidates[at].Patched || candidates[at].ResumedFrom != ""
		}
	}
}

type runFacetPageSelection struct {
	key, sequences string
	reuseRows      bool
}

func listRunSelection(f stateport.RunListFilter, seqs []int64) runFacetPageSelection {
	values := encode(seqs)
	scope := runFacetPageSelection{key: "list:" + values, sequences: values}
	all := f.View == "" || f.View == "all"
	content := f.RunFilter
	content.Repositories = nil
	if all && f.SelectedRepos == nil && f.Branch == "" && f.Agent == "" && f.Words == "" && reuseRunFirstPage(content) {
		// Keep compact list pages separate from generic Runs pages.
		scope.key = "list:" + encode(f.RunFilter)
		scope.reuseRows = true
	}
	return scope
}

func (s *Store) runListRows(ctx context.Context, tx *sql.Tx, scope runFacetPageSelection, generation uint64) ([]stateport.Run, error) {
	key := committedReadKey(scope.key, generation)
	if generation != 0 {
		if rows, ok := s.runPages.load(generation, key); ok {
			return cloneRunPage(rows), nil
		}
	}
	const selection = `SELECT value AS page_sequence FROM json_each(?)`
	args := []any{scope.sequences}
	var runs []stateport.Run
	var size int
	var err error
	if scope.reuseRows {
		runs, size, err = s.readRunListRows(ctx, tx, selection, args)
	} else {
		runs, size, err = readHistoryRows(ctx, tx, runListHistoryQuery(selection, false), args)
	}
	if err == nil && generation != 0 {
		size += cap(runs) * int(reflect.TypeFor[stateport.Run]().Size())
		s.runPages.retain(generation, key, cloneRunPage(runs), size)
	}
	return runs, err
}

func listRunCursor(ctx context.Context, tx *sql.Tx, f stateport.RunListFilter) (int64, error) {
	if f.Cursor == "" {
		return f.Before, nil
	}
	scope := f.RunFilter
	if f.SelectedRepos != nil {
		scope.Repositories = f.SelectedRepos
	}
	return runCursor(ctx, tx, scope)
}

func (s *Store) runListCandidates(ctx context.Context, tx *sql.Tx, f stateport.RunFilter, generation uint64) ([]stateport.RunListCandidate, error) {
	f.Before, f.Cursor, f.Limit, f.Newer = 0, "", 0, false
	key := committedReadKey(encode(f), generation)
	if generation != 0 {
		if rows, ok := s.runFacts.load(generation, key); ok {
			return rows, nil
		}
	}
	rows, size, err := readRunListCandidates(ctx, tx, f)
	if err == nil && generation != 0 {
		s.runFacts.retain(generation, key, rows, size)
	}
	return rows, err
}

func readRunListCandidates(ctx context.Context, tx *sql.Tx, f stateport.RunFilter) ([]stateport.RunListCandidate, int, error) {
	query, args := runListCandidateQuery(f)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, databaseError(err)
	}
	defer rows.Close()
	candidates := []stateport.RunListCandidate{}
	size := 0
	for rows.Next() {
		var row stateport.RunListCandidate
		var summary, origin, patches sql.RawBytes
		if err := rows.Scan(&row.Sequence, &row.Revision, &summary, &origin, &patches, &row.Patched); err != nil {
			return nil, 0, databaseError(err)
		}
		if err := json.Unmarshal(summary, &row.RunListMetadata); err != nil {
			return nil, 0, undecodable(runRecord, err)
		}
		if err := json.Unmarshal(origin, &row.RunListOrigin); err != nil {
			return nil, 0, undecodable(runRecord, err)
		}
		if err := json.Unmarshal(patches, &row.PatchActors); err != nil {
			return nil, 0, undecodable(runRecord, err)
		}
		size += runListCandidateBytes(row)
		candidates = append(candidates, row)
	}
	size += cap(candidates) * int(reflect.TypeFor[stateport.RunListCandidate]().Size())
	return candidates, size, databaseError(rows.Err())
}

func runListCandidateQuery(f stateport.RunFilter) (string, []any) {
	predicate, args := runPredicate(f)
	source, sourceArgs := runListReadSource(f)
	args = append(sourceArgs, args...)
	query := `SELECT runs.sequence,runs.revision,runs.summary,runs.origin,runs.patch_actors,json_array_length(runs.patch_actors)>0
 FROM ` + source + ` WHERE ` + predicate + ` ORDER BY runs.sequence DESC`
	return query, args
}

// Creation bounds belong to the predicate. List reads can walk sequence order
// without forcing the repository-history index and a temporary sort.
func runListReadSource(f stateport.RunFilter) (string, []any) {
	f.Since, f.Until = time.Time{}, nil
	return runReadSource(f)
}

func runListCandidateBytes(row stateport.RunListCandidate) int {
	size := len(row.ID) + len(row.Repo) + len(row.Ref) + len(row.CommitSHA) + len(row.Actor) +
		len(row.WorkflowName) + len(row.WorkflowUID) + len(row.ResumedFrom) + len(row.ResumeUID)
	size += cap(row.PatchActors) * int(reflect.TypeFor[string]().Size())
	for _, actor := range row.PatchActors {
		size += len(actor)
	}
	if row.FinishedAt != nil {
		size += int(reflect.TypeFor[time.Time]().Size())
	}
	return size
}

// Failed lists reuse candidate snapshots between polls instead of repeating counts.
func (read runListRead) aggregatable() bool {
	f := read.filter
	return f.Status != "failed" && read.holdSince != nil && f.HoldFinishedSince == nil && (f.Since.IsZero() || onlyRunListSince(f.RunFilter)) && f.Until == nil && f.Branch == "" && f.Agent == "" && f.Words == ""
}
