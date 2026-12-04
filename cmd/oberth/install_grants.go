package main

import (
	"context"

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
		return previous.InstallationDelegations(ctx)
	}
	return grants, err
}
