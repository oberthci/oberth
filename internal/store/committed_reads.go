package store

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
)

// Validate against SQLite on every call, including commits by other handles and
// processes. Only immutable durable projections are shared; current authority,
// live holds and public response encoding remain with each service request.
// Keys include the full selection and generation. Each working set has the
// 128-entry / 4 MiB bound, and results are detached before delivery.
const committedReadEntries = 128 // Three visible runs for each of 32 panel profiles.

func (cache *generationReads[T]) readCommitted(ctx context.Context, s *Store, selection string, read func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := s.refreshReadGeneration(ctx); err != nil {
		return zero, err
	}
	generation := s.eventGeneration.Load()
	key := encode(struct {
		Selection  string
		Generation uint64
	}{selection, generation})
	return cache.read(ctx, generation, key, func(ctx context.Context) (T, int, error) {
		value, err := read(ctx)
		// Account for decoded storage as well as payload bytes. This encoding occurs
		// only on a miss, never on a repeated panel read or unchanged waiter poll.
		size := 4 * len(encode(value))
		return value, size, err
	})
}

func (s *Store) sharedRunPage(ctx context.Context, filter stateport.RunFilter) ([]stateport.Run, error) {
	filter.Repositories = slices.Clone(filter.Repositories)
	rows, err := s.runPages.readCommitted(ctx, s, encode(filter), func(ctx context.Context) ([]stateport.Run, error) { return s.readRuns(ctx, filter) })
	if err != nil {
		return nil, err
	}
	result := make([]stateport.Run, len(rows))
	for i := range rows {
		result[i] = rows[i].Clone()
	}
	return result, nil
}
