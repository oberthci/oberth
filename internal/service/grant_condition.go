package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) changeAccess(ctx context.Context, c apicontract.Caller, g stateport.GrantChange, reason string) (grantOutcome, error) {
	if g.Kind == stateport.GrantStorePath {
		release, err := s.acquire(ctx, secretKey(g.Repository))
		if err != nil {
			return grantOutcome{}, err
		}
		defer release()
		if !g.Revoke {
			if err := s.checkSecretCondition(ctx, c.Actor, g); err != nil {
				return grantOutcome{}, err
			}
		}
	}
	return s.changeGrant(ctx, c, g, reason)
}

// A condition change must erase every account's old value before a new grant
// can claim isolation. The repository's secret fence serializes this with puts.
func (s *Service) checkSecretCondition(ctx context.Context, who actor.Actor, g stateport.GrantChange) error {
	snapshot, err := s.c.People.Grants.Grants(ctx, []string{g.Repository})
	if err != nil {
		return err
	}
	q := apicontract.SecretPutArgs{Repo: g.Repository, Workflow: g.File, Step: g.Step, Secret: g.Path}
	for _, existing := range snapshot.Grants {
		if existing.Revoke && existing.Kind == g.Kind && existing.Repository == g.Repository && existing.File == g.File && existing.Step == g.Step && existing.Path == g.Path {
			return s.deleteSecret(ctx, who, existing)
		}
		if secretGranted(existing, q) && existing.DefaultBranchOnly != g.DefaultBranchOnly {
			return conditionRefusal("change")
		}
	}
	return nil
}

func conditionRefusal(code string) error {
	reason := "Stored-secret grant condition would change."
	remedy := "Repeat the saved condition to rotate; change it with oberth access revoke, oberth access allow, then secret put."
	if code == "release" {
		reason = "Default-branch-only grants cannot target release workflows."
		remedy = "Grant release credentials without --default-branch-only; release tag admission protects them."
	}
	return publicerr.New(publicerr.InvalidInput, reason, remedy, nil)
}
