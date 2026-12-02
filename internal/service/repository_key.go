package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) repositoryKey(ctx context.Context, a actor.Actor, r stateport.Repository, change repositoryChange) (apicontract.RepositoryIdentity, error) {
	operation := change.Action
	release, err := s.acquire(ctx, secretKey(r.Canonical))
	if err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	defer release()
	name := "repo_key_" + operation
	if operation == "create" {
		name = "repo_add"
	}
	a, err = s.peopleAllow(ctx, a, name)
	if err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	action := s.peopleAction(a, "administration", change.Reason, r.Canonical)
	if err := s.c.People.Admin.RecordAdministration(ctx, action, model.AuditAction{Actor: a.Identity, Action: "repository.key." + operation, ResourceType: "repository", ResourceID: r.Canonical}); err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	return s.c.People.Administration.RepositoryIdentity(ctx, r, operation)
}

func (s *Service) prepareRepositoryKey(ctx context.Context, c apicontract.Caller, q apicontract.RepoKeyShowArgs, operation string) (apicontract.Call[apicontract.RepositoryIdentity], error) {
	return prepareAdmin(s, ctx, c, adminOperation[apicontract.RepositoryIdentity]{"repo_key_" + operation, func(ctx context.Context, a actor.Actor) (apicontract.RepositoryIdentity, error) {
		r, err := s.resolveRepo(ctx, a, q.Repo)
		if err != nil {
			return apicontract.RepositoryIdentity{}, err
		}
		return s.repositoryKey(ctx, a, r, repositoryChange{Action: operation, Reason: q.Reason})
	}})
}
func (s *Service) PrepareRepoKeyShow(ctx context.Context, c apicontract.Caller, q apicontract.RepoKeyShowArgs) (apicontract.Call[apicontract.RepositoryIdentity], error) {
	return s.prepareRepositoryKey(ctx, c, q, "show")
}
func (s *Service) PrepareRepoKeyRotate(ctx context.Context, c apicontract.Caller, q apicontract.RepoKeyRotateArgs) (apicontract.Call[apicontract.RepositoryIdentity], error) {
	return s.prepareRepositoryKey(ctx, c, apicontract.RepoKeyShowArgs(q), "rotate")
}
func (s *Service) PrepareRepoKeyRemove(ctx context.Context, c apicontract.Caller, q apicontract.RepoKeyRemoveArgs) (apicontract.Call[apicontract.RepositoryIdentity], error) {
	return s.prepareRepositoryKey(ctx, c, apicontract.RepoKeyShowArgs(q), "remove")
}
