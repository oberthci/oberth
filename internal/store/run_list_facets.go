package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) ReadRunList(ctx context.Context, f stateport.RunListFilter, held func(stateport.Run) bool) (stateport.RunListPage, error) {
	if err := validateRunFilter(f.RunFilter); err != nil {
		return stateport.RunListPage{}, err
	}
	if !stateport.ValidRunListView(f.View) {
		return stateport.RunListPage{}, refuse(invalid, nil)
	}
	// Hold observers use the ordinary read pool. Keep their reads independent
	// from the connection pinning this list's durable selection.
	tx, err := s.auditReaders.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return stateport.RunListPage{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	cursor, err := listRunCursor(ctx, tx, f)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	candidates, err := readRunListCandidates(ctx, tx, f)
	if err != nil {
		return stateport.RunListPage{}, err
	}
	seqs, page := stateport.SelectRunList(f, candidates, cursor, held)
	if len(seqs) == 0 {
		return page, nil
	}
	selection := `SELECT value AS page_sequence FROM json_each(?)`
	args := []any{encode(seqs)}
	if reuseRunFirstPage(f.RunFilter) && f.SelectedRepos == nil {
		page.Runs, _, err = s.readRunRows(ctx, tx, selection, args)
	} else {
		page.Runs, _, err = readHistoryRows(ctx, tx, runHistoryQuery(selection, false), args)
	}
	patched := make(map[int64]bool, len(page.Runs))
	for _, c := range candidates {
		if c.Patched || c.Origin.Resumed() {
			patched[c.Sequence] = true
		}
	}
	for i := range page.Runs {
		page.Runs[i].Patched = patched[page.Runs[i].Sequence]
	}
	return page, err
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

func readRunListCandidates(ctx context.Context, tx *sql.Tx, f stateport.RunListFilter) ([]stateport.RunListCandidate, error) {
	predicate, args := runPredicate(f.RunFilter)
	const patchActors = `(SELECT json_group_array(DISTINCT actor) FROM assist_cycles WHERE run_id=runs.id AND (patch_state='sealed' OR fix_sha != ''))`
	const patched = `EXISTS(SELECT 1 FROM assist_cycles WHERE run_id=runs.id AND (fix_sha != '' OR (patch_state='sealed' AND outcome IN ('passed','resumed'))))`
	rows, err := tx.QueryContext(ctx, `SELECT sequence,summary,origin,`+patchActors+`,`+patched+`
 FROM runs JOIN repositories ON repositories.id=runs.repo_id WHERE `+predicate, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	candidates := []stateport.RunListCandidate{}
	for rows.Next() {
		var row stateport.RunListCandidate
		var summary, origin, patches string
		if err := rows.Scan(&row.Sequence, &summary, &origin, &patches, &row.Patched); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(summary), &row.RunSummary); err != nil {
			return nil, undecodable(runRecord, err)
		}
		if err := json.Unmarshal([]byte(origin), &row.Origin); err != nil {
			return nil, undecodable(runRecord, err)
		}
		if err := json.Unmarshal([]byte(patches), &row.PatchActors); err != nil {
			return nil, databaseError(err)
		}
		candidates = append(candidates, row)
	}
	return candidates, databaseError(rows.Err())
}
