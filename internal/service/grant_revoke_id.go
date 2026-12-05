package service

import (
	"context"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// An ID is compared with saved grants, never parsed into unchecked selectors.
// This repair path cannot create a new tuple or relax approval validation.
func (s *Service) prepareRevokeID(ctx context.Context, c apicontract.Caller, q apicontract.AccessRevokeArgs) (apicontract.Call[apicontract.Receipt], error) {
	given := grantGiven(apicontract.AccessAllowArgs{Identity: q.Identity, Producer: q.Producer, Audience: q.Audience, Claim: q.Claim, Secret: q.Secret, Step: q.Step, Tier: q.Tier, Workflow: q.Workflow})
	if name := apicontract.RevokeIDArgumentProblem(func(name string) bool { return name == "kind" && q.Kind != "" || given(name) }); name != "" {
		return nil, bad(name)
	}
	a, err := s.accessActor(ctx, c.Actor, "access_revoke", "")
	if err != nil {
		return nil, err
	}
	r, err := s.resolveRepo(ctx, a, q.Repo)
	if err != nil {
		return nil, err
	}
	if _, err := s.savedGrant(ctx, r.Canonical, q.GrantID); err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.Receipt, error) {
		live, err := s.accessActor(ctx, a, "access_revoke", "")
		if err != nil {
			return apicontract.Receipt{}, err
		}
		if _, err := s.resolveRepo(ctx, live, r.Canonical); err != nil {
			return apicontract.Receipt{}, err
		}
		g, err := s.savedGrant(ctx, r.Canonical, q.GrantID)
		if err != nil {
			return apicontract.Receipt{}, err
		}
		g.Revoke, g.Dismiss = true, false
		c.Actor = live
		out, err := s.applyDelegatedAccess(ctx, c, g, q.Reason)
		return apicontract.Receipt{ID: out.ID, State: out.Status, Warning: out.Warning}, err
	}), nil
}

func (s *Service) savedGrant(ctx context.Context, repo, id string) (stateport.GrantChange, error) {
	snapshot, err := s.c.People.Grants.Grants(ctx, []string{repo})
	if err != nil {
		return stateport.GrantChange{}, err
	}
	var found stateport.GrantChange
	matches := 0
	for _, g := range snapshot.Grants {
		if g.Repository == repo && grantID(g) == id {
			found = g
			matches++
		}
	}
	if matches != 1 {
		return stateport.GrantChange{}, bad("grant_id")
	}
	return found, nil
}
