package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (a *AuthorityReader) scopedGrants(ctx context.Context, s Scope) (stateport.AuthoritySnapshot, error) {
	snap, err := a.config.Grants(ctx, []string{s.Repository})
	if err != nil {
		return stateport.AuthoritySnapshot{}, err
	}
	snap.Grants = slices.DeleteFunc(slices.Clone(snap.Grants), func(g stateport.GrantChange) bool {
		return g.Revoke || g.Dismiss || g.Repository != s.Repository || g.File != "" && g.File != s.File
	})
	if slices.ContainsFunc(snap.Grants, func(g stateport.GrantChange) bool { return g.DefaultBranchOnly }) {
		if err := a.defaultBranchGrant(ctx, s); err != nil {
			return stateport.AuthoritySnapshot{}, err
		}
	}
	return snap, nil
}

// defaultBranchGrant uses the release ancestry reader: cached heads and saved
// answers cannot authorize a conditional grant, even during a forge outage.
func (a *AuthorityReader) defaultBranchGrant(ctx context.Context, s Scope) error {
	if a.config.DefaultAncestor == nil || s.Ref.Validate() != nil {
		return refusal("grant_head", nil)
	}
	head, reachable, err := a.config.DefaultAncestor(ctx, sourcecontract.Revision{Repository: s.Repository, Commit: s.Ref.CommitSHA})
	if err != nil || head.Validate() != nil || !strings.HasPrefix(head.Name, "refs/heads/") {
		return refusal("grant_head", nil)
	}
	if s.Ref.Name != head.Name {
		return refusal("grant_ref", nil)
	}
	if !reachable {
		return refusal("grant_history", nil)
	}
	return nil
}

func authorityFailure(err error, ref, file string) *Refusal {
	var bound *Refusal
	if errors.As(err, &bound) {
		return admissionFailure(err, ref, file)
	}
	return refusal("decision", err)
}
