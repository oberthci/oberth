package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
)

// Advice is optional; a missing issue observation must not break run reads.
func (s *Service) runClaimNext(ctx context.Context, a actor.Actor, r stateport.Run, next string) string {
	if s.c.People.Issues == nil || r.Origin.Actor != a.Identity || !strings.HasPrefix(r.Ref, "refs/heads/") {
		return next
	}
	reader, err := s.peopleAllow(ctx, a, "issue_get")
	if err != nil {
		return next
	}
	issues, err := s.c.People.Issues.RunIssues(ctx, issueReadScope(reader), stateport.IssueBranch{Repo: r.Repo, Ref: r.Ref})
	if err != nil {
		return next
	}
	for _, linked := range issues {
		issue, err := s.issue(ctx, reader, linked.ID)
		if err == nil && issue.Next != "" {
			return issue.Next
		}
	}
	return next
}
