package apicontract

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"slices"
)

// ExplicitUplinkScope requires a deliberate choice before granting repository access.
// Only the single wildcard spells an unrestricted grant.
func ExplicitUplinkScope(scope []string) ([]string, error) {
	if len(scope) == 1 && scope[0] == "*" {
		return []string{}, nil
	}
	if len(scope) == 0 {
		return nil, publicerr.New(publicerr.InvalidInput, "Choose an explicit uplink scope.", `Pass --scope '["origin"]' for an upstream or --scope '["*"]' for all repositories.`, nil)
	}
	if slices.Contains(scope, reponame.PushOnlyScope) {
		repositories := slices.DeleteFunc(slices.Clone(scope), func(v string) bool { return v == reponame.PushOnlyScope })
		if len(scope) != 2 || len(repositories) != 1 {
			return nil, pushScopeError()
		}
		if _, err := reponame.ParseRepository(repositories[0]); err != nil {
			return nil, pushScopeError()
		}
	}
	return append([]string{}, scope...), nil
}

func pushScopeError() error {
	return publicerr.New(publicerr.InvalidInput, "Choose one push-only repository.", `Use [":push","upstream/organization/name"].`, nil)
}
