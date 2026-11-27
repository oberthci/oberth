package store

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
)

// Recovery enumerates only the retained bounded step receipt keys. Hot reads
// continue to require an explicit selected page through NativeTiming.
func (s *Store) NativeTimingPaths(ctx context.Context, run string) ([]string, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT path FROM native_timing WHERE run_id=? AND kind='step' ORDER BY path LIMIT ?`, run, stateport.NativeTimingKeys)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	paths := []string{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, databaseError(err)
		}
		paths = append(paths, path)
	}
	return paths, databaseError(rows.Err())
}
