package store

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func runCountsQuery(scope []string) (string, []any) {
	predicate, args := scopePredicate("repositories.canonical", scope)
	return `SELECT runs.status,count(*) FROM runs JOIN repositories ON repositories.id=runs.repo_id WHERE ` + predicate + ` GROUP BY runs.status`, args
}

func (s *Store) RunCounts(ctx context.Context, scope []string) (map[stepmodel.RunStatus]int, error) {
	query, args := runCountsQuery(scope)
	rows, err := s.readers.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	counts := map[stepmodel.RunStatus]int{}
	for rows.Next() {
		var status stepmodel.RunStatus
		var n int
		if err = rows.Scan(&status, &n); err != nil {
			return nil, databaseError(err)
		}
		counts[status] = n
	}
	return counts, databaseError(rows.Err())
}

func runCountGroupsQuery(f stateport.RunFilter) (string, []any) {
	predicate, args := runPredicate(f)
	source, sourceArgs := runReadSource(f)
	args = append(sourceArgs, args...)
	query := `SELECT repositories.canonical,runs.status,count(*) FROM ` + source + ` WHERE ` + predicate + ` GROUP BY repositories.canonical,runs.status ORDER BY repositories.canonical,runs.status`
	return query, args
}
func (s *Store) RunCountGroups(ctx context.Context, f stateport.RunFilter) ([]stateport.RunCountGroup, error) {
	query, args := runCountGroupsQuery(f)
	rows, err := s.readers.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	out := []stateport.RunCountGroup{}
	for rows.Next() {
		var group stateport.RunCountGroup
		if err = rows.Scan(&group.Repo, &group.Status, &group.Count); err != nil {
			return nil, databaseError(err)
		}
		out = append(out, group)
	}
	return out, databaseError(rows.Err())
}
