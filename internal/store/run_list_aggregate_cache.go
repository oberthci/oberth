package store

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
)

// Counts and seeks are durable facts. Hold observations and their effect on
// running/held membership are applied afresh to detached facts on every read.
type aggregateRunFacts struct {
	page      stateport.RunListPage
	selection *aggregateRunSelection
}

type aggregateRunSelection struct {
	sequences []int64
	patched   map[int64]bool
}

func (s *Store) aggregateRunFacts(ctx context.Context, tx *sql.Tx, read runListRead) (aggregateRunFacts, error) {
	key := committedReadKey("aggregate:"+encode([]any{read.filter, read.cursor}), read.generation)
	if read.generation != 0 {
		if facts, ok := s.runAggregates.load(read.generation, key); ok {
			return facts.clone(), nil
		}
	}
	page, err := readRunListAggregates(ctx, tx, read.filter, read.cursor)
	if err == nil && page.Counts.Today != nil {
		query, args := runDayCountQuery(read.filter)
		err = databaseError(tx.QueryRowContext(ctx, query, args...).Scan(page.Counts.Today))
	}
	facts := aggregateRunFacts{page: page}
	if err != nil {
		return facts, err
	}
	if read.filter.View != "held" && read.filter.View != "running" {
		selection, err := readAggregateRunSelection(ctx, tx, read, nil)
		if err != nil {
			return facts, err
		}
		facts.selection = &selection
	}
	if read.generation != 0 {
		// Include map buckets, slice headers and detached string storage.
		size := 8*len(encode(page)) + 512
		if facts.selection != nil {
			size += len(facts.selection.sequences) * 64
		}
		s.runAggregates.retain(read.generation, key, facts, size)
	}
	return facts.clone(), nil
}

func (f aggregateRunFacts) clone() aggregateRunFacts {
	if f.page.Counts.Today != nil {
		f.page.Counts.Today = new(*f.page.Counts.Today)
	}
	f.page.Counts.Views = maps.Clone(f.page.Counts.Views)
	f.page.Counts.Repositories = maps.Clone(f.page.Counts.Repositories)
	f.page.Suggestions.Repos = slices.Clone(f.page.Suggestions.Repos)
	f.page.Suggestions.Agents = slices.Clone(f.page.Suggestions.Agents)
	return f
}

func readAggregateRunSelection(ctx context.Context, tx *sql.Tx, read runListRead, held []int64) (aggregateRunSelection, error) {
	query, args := runListAggregatePageQuery(read.filter, read.cursor, held)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return aggregateRunSelection{}, databaseError(err)
	}
	defer rows.Close()
	selection := aggregateRunSelection{sequences: []int64{}, patched: map[int64]bool{}}
	for rows.Next() {
		var seq int64
		var patch bool
		if err := rows.Scan(&seq, &patch); err != nil {
			return selection, databaseError(err)
		}
		selection.sequences = append(selection.sequences, seq)
		selection.patched[seq] = patch
	}
	return selection, databaseError(rows.Err())
}

// Live membership is observed afresh; never retain this selection with the
// generation's durable aggregates. Patch facts come from the same read snapshot.
func heldRunSelection(sequences []int64, candidates []stateport.RunListCandidate) *aggregateRunSelection {
	selection := &aggregateRunSelection{sequences: sequences, patched: make(map[int64]bool, len(sequences))}
	for _, sequence := range sequences {
		selection.patched[sequence] = false
	}
	for _, candidate := range candidates {
		if _, ok := selection.patched[candidate.Sequence]; ok {
			selection.patched[candidate.Sequence] = candidate.Patched
		}
	}
	return selection
}
