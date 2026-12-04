package main

import (
	"context"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *installationSnapshot) authorityGrants(ctx context.Context) ([]stateport.GrantChange, error) {
	grants, err := s.remote.InstallationDelegations(ctx)
	if s.connectPrevious != nil && err != nil && publicerr.Classify(err).Code() == publicerr.Forbidden {
		previous, previousErr := s.previousClient()
		if previousErr != nil {
			return nil, previousErr
		}
		grants, err = previous.InstallationDelegations(ctx)
	}
	return grantChanges(grants), err
}

// grantChanges maps client delegation facts onto the installer's grant model.
func grantChanges(grants []client.Delegation) []stateport.GrantChange {
	var changes []stateport.GrantChange
	for _, g := range grants {
		changes = append(changes, stateport.GrantChange{Kind: stateport.GrantKind(g.Kind), Repository: g.Repository, Path: g.Path, Revoke: g.Revoked})
	}
	return changes
}
