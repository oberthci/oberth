package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// SecretAccounts derives principals from logical selectors. A portable
// archive may never supply store addresses, mount names or account names.
func SecretAccounts(q apicontract.SecretPutArgs, scope apicontract.SecretScope) ([]string, error) {
	if scope.Tier != "ci" && scope.Tier != "release" || scope.Tier == "release" && scope.DefaultBranchOnly {
		return nil, secretRestoreProblem()
	}
	g, err := grantInput(apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret, DefaultBranchOnly: scope.DefaultBranchOnly})
	if err != nil {
		return nil, err
	}
	return grantAccounts(g, scope.Tier == "release")
}

// The repository fence covers grant changes and ordinary writes. Check all
// accounts before touching the first one, even if the caller just checked.
func (s *Service) checkSecretRestore(ctx context.Context, body apicontract.SecretPutBody, accounts []string) error {
	expected, err := SecretAccounts(body.SecretPutArgs, *body.Restore)
	if err != nil || !slices.Equal(expected, accounts) {
		return secretRestoreProblem()
	}
	for _, account := range accounts {
		present, err := s.c.People.SecretWriter.Present(ctx, account, body.Secret)
		if err != nil || present {
			return secretRestoreProblem()
		}
	}
	return nil
}

func secretRestoreProblem() error {
	return publicerr.New(publicerr.InvalidInput, "Secret restore needs an empty grant.", "Approve the exact original scope on an isolated target and check that all its accounts are empty.", nil)
}
