package app

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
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
	return snap, nil
}

// defaultBranchGrant uses the release ancestry reader: cached heads and saved
// answers cannot authorize a conditional grant, even during a forge outage.
func (a *AuthorityReader) defaultBranchGrant(ctx context.Context, s Scope) string {
	read := a.config.DefaultAncestor
	if s.defaultAncestor != nil {
		read = s.defaultAncestor
	}
	if read == nil || s.Ref.Validate() != nil {
		return admissioncontract.CredentialUnverifiedReason
	}
	head, reachable, err := read(ctx, sourcecontract.Revision{Repository: s.Repository, Commit: s.Ref.CommitSHA})
	if err != nil || head.Validate() != nil || !strings.HasPrefix(head.Name, "refs/heads/") {
		return admissioncontract.CredentialUnverifiedReason
	}
	if !reachable || s.Ref.Name != head.Name {
		return admissioncontract.CredentialWithheldReason
	}
	return ""
}
