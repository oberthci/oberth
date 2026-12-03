package store

import (
	"context"
	"slices"
	"strings"
)

// RepositoryScope expands upstream and exact repository grants before reads.
func (s *Store) RepositoryScope(ctx context.Context, upstreams []string) ([]string, error) {
	if upstreams == nil {
		return nil, ctx.Err()
	}
	result := make([]string, 0)
	if len(upstreams) == 0 {
		return result, ctx.Err()
	}
	if err := s.refreshReadGeneration(ctx); err != nil {
		return nil, err
	}
	upstreams = slices.Clone(upstreams)
	generation := s.eventGeneration.Load()
	key := encode(struct {
		Upstreams  []string
		Generation uint64
	}{upstreams, generation})
	value, err := s.repositoryScopes.read(ctx, generation, key, func(ctx context.Context) ([]string, int, error) {
		value, err := s.repositoryScope(ctx, upstreams)
		return value, repositoryScopeBytes(value), err
	})
	return slices.Clone(value), err
}

func (s *Store) repositoryScope(ctx context.Context, upstreams []string) ([]string, error) {
	result := make([]string, 0)
	predicate, args := repositoryScopePredicate("canonical", "upstream", upstreams)
	rows, err := s.readers.QueryContext(ctx, `SELECT canonical FROM repositories WHERE `+predicate+` ORDER BY canonical`, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, databaseError(err)
		}
		result = append(result, name)
	}
	return result, databaseError(rows.Err())
}

func repositoryScopeBytes(repositories []string) int {
	size := 24 + cap(repositories)*16
	for _, repository := range repositories {
		size += len(repository)
	}
	return size
}

// repositoryScopePredicate applies the same grants to catalogue and issue reads.
func repositoryScopePredicate(repository, upstream string, scope []string) (string, []any) {
	if scope == nil {
		return "1=1", nil
	}
	upstreams, repositories, repositoryUpstreams := []string{}, []string{}, []string{}
	for _, name := range scope {
		if strings.Contains(name, "/") {
			repositories = append(repositories, name)
			prefix, _, _ := strings.Cut(name, "/")
			repositoryUpstreams = append(repositoryUpstreams, prefix)
		} else {
			upstreams = append(upstreams, name)
		}
	}
	u, args := scopePredicate(upstream, upstreams)
	r, repoArgs := scopePredicate(repository, repositories)
	if len(repositories) == 0 {
		return u, args
	}
	prefixes, prefixArgs := scopePredicate(upstream, repositoryUpstreams)
	r = "(" + prefixes + " AND " + r + ")"
	repoArgs = append(prefixArgs, repoArgs...)
	if len(upstreams) == 0 {
		return r, repoArgs
	}
	return "(" + u + " OR " + r + ")", append(args, repoArgs...)
}
