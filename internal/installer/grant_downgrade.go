package installer

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/mod/semver"
)

func (m Maintenance) checkGrantDowngrade(ctx context.Context, target, current string) error {
	// Published v0.30.28 is the first release with delegated grant kinds; include its prereleases.
	const firstDelegations = "v0.30.28-0"
	if semver.Compare(current, firstDelegations) < 0 || semver.Compare(target, current) >= 0 || semver.Compare(target, firstDelegations) >= 0 {
		if m.ForceDowngradeWithoutGrantCheck {
			return problem("authority-override-unused", nil)
		}
		return nil
	}
	if m.AuthorityGrants == nil {
		return problem("wiring", nil)
	}
	grants, err := m.AuthorityGrants(ctx)
	if err != nil {
		return m.unreadableGrantDowngrade(ctx, target, err)
	}
	if m.ForceDowngradeWithoutGrantCheck {
		return problem("authority-override", nil)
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

// Unknown grants cannot be enumerated while the server is offline. Recovery
// explicitly inventories both kinds before revoking each returned repo/identity.
const GrantDowngradeRecovery = `Grant check bypassed for an unreadable server. After recovery:
Use a v0.30.28-or-newer client and server to inspect and revoke surviving delegations before another downgrade:
oberth access list --kind release-rerun --json
oberth access list --kind release-identity --json
For every approved row, substitute its repo and path (identity) in the matching command:
oberth access revoke --kind release-rerun --repo '<repo>' --identity '<path>'
oberth access revoke --kind release-identity --repo '<repo>' --identity '<path>'
Keep release delegation disabled until both lists contain no approved grants.`

func (m Maintenance) unreadableGrantDowngrade(ctx context.Context, target string, err error) error {
	// Permission, protocol, certificate and malformed-reply errors do not prove
	// that the live server is unavailable. Cancellation never authorizes writes.
	if !m.ForceDowngradeWithoutGrantCheck || ctx.Err() != nil || !unreadableServer(err) {
		return described("authority-read", err, "Target: "+target)
	}
	if m.LiveState == nil || m.DowngradeWarning == nil {
		return problem("wiring", nil)
	}
	// A failed grant endpoint alone is insufficient: independently probe the
	// live server metadata and refuse if that endpoint can still be read.
	_, probeErr := m.LiveState(ctx)
	if ctx.Err() != nil || !unreadableServer(probeErr) {
		return problem("authority-override", probeErr)
	}
	return m.DowngradeWarning(GrantDowngradeRecovery)
}

func unreadableServer(err error) bool {
	var operation *net.OpError
	var network net.Error
	return errors.As(err, &operation) && operation.Op == "dial" || errors.As(err, &network) && network.Timeout()
}
