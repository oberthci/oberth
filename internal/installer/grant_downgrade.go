package installer

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/mod/semver"
)

func (m Maintenance) checkGrantDowngrade(ctx context.Context, target, current string) error {
	// Published v0.30.28 is the first release with delegated grant kinds; include its prereleases.
	const firstDelegations = "v0.30.28-0"
	if semver.Compare(current, firstDelegations) < 0 || semver.Compare(target, current) >= 0 || semver.Compare(target, firstDelegations) >= 0 {
		return nil
	}
	if m.AuthorityGrants == nil {
		return problem("wiring", nil)
	}
	grants, err := m.AuthorityGrants(ctx)
	if err != nil {
		return described("authority-read", err, "Target: "+target)
	}
	var commands []string
	for _, grant := range grants {
		if grant.Kind.DelegatesRelease() && !grant.Revoke {
			commands = append(commands, publicerr.DelegationRevokeCommand(string(grant.Kind), grant.Repository, grant.Path))
		}
	}
	if len(commands) == 0 {
		return nil
	}
	slices.Sort(commands)
	commands = slices.Compact(commands)
	return described("authority-downgrade", nil, "Revoke these repository grants before downgrading:\n"+strings.Join(commands, "\n"))
}
