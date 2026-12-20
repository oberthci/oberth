package store

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
)

// Validate against SQLite on every call, including commits by other handles and
// processes. Only immutable durable projections are shared; current authority,
// live holds and public response encoding remain with each service request.
// Keys include the full selection and generation. The run-page working set has
// a 128-entry / 4 MiB accounting bound; delivered results are detached.
const committedReadEntries = 128 // Three visible runs for each of 32 panel profiles.

func (cache *generationReads[T]) readCommitted(ctx context.Context, s *Store, selection string, read func(context.Context) (T, int, error)) (T, error) {
	var zero T
	if err := s.refreshReadGeneration(ctx); err != nil {
		return zero, err
	}
	generation := s.eventGeneration.Load()
	return cache.read(ctx, generation, committedReadKey(selection, generation), read)
}

func committedReadKey(selection string, generation uint64) string {
	return encode(struct {
		Selection  string
		Generation uint64
	}{selection, generation})
}

func (s *Store) sharedRunPage(ctx context.Context, filter stateport.RunFilter) ([]stateport.Run, error) {
	filter.Repositories = slices.Clone(filter.Repositories)
	rows, err := s.runPages.readCommitted(ctx, s, encode(filter), func(ctx context.Context) ([]stateport.Run, int, error) { return s.readRunPage(ctx, filter) })
	if err != nil {
		return nil, err
	}
	return cloneRunPage(rows), nil
}

func cloneRunPage(rows []stateport.Run) []stateport.Run {
	result := make([]stateport.Run, len(rows))
	for i := range rows {
		result[i] = rows[i].Clone()
	}
	return result
}
