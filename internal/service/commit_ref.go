package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// commitQuery binds a public ref to the mirror's current commit, after scope.
// Run IDs and revision selectors retain the existing run-selection rule.
func (s *Service) commitQuery(ctx context.Context, a actor.Actor, q runQuery) (runQuery, error) {
	if q.ID != "" {
		return q, nil
	}
	ref := commitNamedRef(q)
	namedRef := ref != ""
	if q.Repo != "" || namedRef {
		var err error
		q.Repo, err = s.commitRepository(ctx, a, q.Repo)
		if err != nil {
			return q, err
		}
	}
	if !namedRef {
		return q, nil
	}
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	revision, err := s.c.Git.ResolveRef(ctx, q.Repo, ref)
	if err != nil {
		return q, runLookupError(err)
	}
	if revision.CommitSHA == "" {
		return q, bad("ref")
	}
	q.SHA, q.Ref = revision.CommitSHA, ""
	return q, nil
}

func commitNamedRef(q runQuery) string {
	if q.SHA != "" {
		if strings.HasPrefix(q.SHA, "refs/") {
			return q.SHA
		}
		return ""
	}
	if q.Ref == "" || validID(q.Ref) {
		return ""
	}
	return q.Ref
}

func (s *Service) commitRepository(ctx context.Context, a actor.Actor, selector string) (string, error) {
	if selector != "" {
		repo, err := s.resolveRepo(ctx, a, selector)
		return repo.Canonical, runLookupError(err)
	}
	scope, err := s.repositoryScope(ctx, a)
	if err != nil {
		return "", err
	}
	rows, err := s.c.Catalog.Repositories(ctx, stateport.CatalogFilter{Repositories: scope, Limit: 2, IncludeArchived: true})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", refuse(runMissing)
	}
	if len(rows) != 1 {
		return "", bad("repo")
	}
	return rows[0].Canonical, nil
}

func commitRevision(q runQuery) string {
	sha := q.SHA
	if sha == "" {
		sha = q.Ref
	}
	if len(sha) == 40 && validID(sha) {
		return sha
	}
	return ""
}

func noCommitRun(sha string) error {
	return &commitRunAbsence{sha}
}

type commitRunAbsence struct{ sha string }

func (e *commitRunAbsence) Error() string { return e.Unwrap().Error() }
func (e *commitRunAbsence) Unwrap() error {
	return publicerr.New(publicerr.NotFound, "No run for commit "+e.sha+".", "Observe this commit with oberth commit wait; no work is submitted.", nil)
}
func missingCommitRun(err error) bool { var missing *commitRunAbsence; return errors.As(err, &missing) }

func (s *Service) commitRun(ctx context.Context, a actor.Actor, q runQuery) (stateport.Run, error) {
	r, err := s.resolveRun(ctx, a, q)
	if isMissing(err) && commitRevision(q) != "" {
		// Absence names the resolved commit, so confirm current read authority.
		sha, authErr := authorizedRead(ctx, s, readAuthority{a, q.Action}, func(ctx context.Context, current actor.Actor) (string, error) {
			if q.Repo != "" {
				if _, err := s.resolveRepo(ctx, current, q.Repo); err != nil {
					return "", runLookupError(err)
				}
			}
			return commitRevision(q), nil
		})
		if authErr != nil {
			return r, authErr
		}
		return r, noCommitRun(sha)
	}
	return r, err
}

func (s *Service) statusView(ctx context.Context, a actor.Actor, r stateport.Run) (stepmodel.RunSummary, error) {
	live, err := s.viewHolds(ctx, a, r)
	if err != nil {
		return stepmodel.RunSummary{}, err
	}
	named, err := s.holdNameSteps(ctx, r, live)
	if err != nil {
		return stepmodel.RunSummary{}, err
	}
	view, err := s.viewWithHolds(ctx, a, named, live)
	if r.Steps == nil {
		view.Steps = nil
	}
	return view, err
}

func (s *Service) waitCommitRun(ctx context.Context, a actor.Actor, q runQuery, timeout time.Duration) (apicontract.WaitResult, error) {
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sub := s.c.Events.Subscribe(stateport.ChangeScope{Repositories: []string{q.Repo}})
	defer sub.Close()
	for {
		current, err := s.allow(ctx, a, q.Action)
		if err != nil {
			return apicontract.WaitResult{}, err
		}
		r, err := s.commitRun(ctx, current, q)
		if err == nil {
			deadline, _ := wait.Deadline()
			remaining := time.Until(deadline) //nolint:forbidigo // Context deadlines use Go’s monotonic clock, virtualized by synctest.
			return s.wait(ctx, stateport.RunState{RunSummary: r.RunSummary, Revision: r.Revision}, waitOptions{timeout: remaining, changed: sub.C, run: r, actor: current, action: q.Action, endCursor: q.HoldEndCursor})
		}
		if !missingCommitRun(err) {
			return apicontract.WaitResult{}, err
		}
		select {
		case <-ctx.Done():
			return apicontract.WaitResult{}, ctx.Err()
		case <-s.ctx.Done():
			return apicontract.WaitResult{}, refuse(unavailable)
		case <-wait.Done():
			return s.commitWaitTimeout(ctx, current, q)
		case <-sub.C:
		}
	}
}

func (s *Service) commitWaitTimeout(ctx context.Context, a actor.Actor, q runQuery) (apicontract.WaitResult, error) {
	return authorizedRead(ctx, s, readAuthority{a, q.Action}, func(ctx context.Context, current actor.Actor) (apicontract.WaitResult, error) {
		r, err := s.commitRun(ctx, current, q)
		if missingCommitRun(err) {
			return apicontract.WaitResult{CommitSHA: commitRevision(q), TimedOut: true, HoldEndCursor: q.HoldEndCursor}, nil
		}
		if err != nil {
			return apicontract.WaitResult{}, err
		}
		view, err := s.view(ctx, current, r)
		if err != nil {
			return apicontract.WaitResult{}, err
		}
		return apicontract.WaitResult{Run: &view, UnarmedSteps: unarmedSteps(r), TimedOut: true, HoldEndCursor: q.HoldEndCursor}, nil
	})
}
