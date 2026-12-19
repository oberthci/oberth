package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) failedRunAdvice(ctx context.Context, a actor.Actor, r stateport.Run, record *apicontract.RunRecord) string {
	next := record.Next
	// Defer to an existing saved patch or a newer run on this branch.
	if next.Name == "run_patch" || next.Message == "newer run" {
		return ""
	}
	if failureCanPush(r) && s.pushAllowed(ctx, a, r) {
		return s.failedPushAdvice(ctx, a, r, record)
	}
	if next.Before == "push_fix" || next.Before == "push_resume" {
		record.Next = nextReadCommand(r)
	}
	return failedRerunAdvice(a, r.Origin)
}

func failedRerunAdvice(a actor.Actor, origin model.RunOrigin) string {
	prefix := failedRunAdvicePrefix(origin)
	if a.PushOnly() {
		return prefix + "Ask an operator to rerun."
	}
	return prefix + "Rerun for a full unassisted run."
}

func failureCanPush(r stateport.Run) bool {
	return strings.HasPrefix(r.Ref, "refs/heads/") && r.Failed > 0 &&
		(r.Failure == nil || r.Failure.Class == stepmodel.FailureAuthor)
}

func (s *Service) failedPushAdvice(ctx context.Context, a actor.Actor, r stateport.Run, record *apicontract.RunRecord) string {
	prefix := failedRunAdvicePrefix(r.Origin)
	before := record.Next.Before
	if before != "push_full_run" && lateFailure(r) && s.pushResumeAdvice(ctx, a, r) {
		record.Next = nextReadCommand(r)
		record.Next.Before = "push_resume"
		return fmt.Sprintf("%sFix and push with -o oberth.resume=1 to retry about %d of %d steps.", prefix, r.Total-r.Passed, r.Total)
	}
	if before != "fix_commit_push" {
		record.Next = nextReadCommand(r)
		record.Next.Before = "push_full_run"
	}
	return prefix + "Fix and push with -o oberth.run=1."
}

func failedRunAdvicePrefix(origin model.RunOrigin) string {
	switch {
	case origin.Assisted || origin.Resumed():
		return "Assisted run failed. "
	case origin.AssistanceExclusion.Reason == model.AssistanceHeld, origin.AssistanceExclusion.Reason == model.AssistanceHoldExpired:
		return "Hold ended without a resume. "
	case origin.HoldExcluded:
		return "Hold outcome unavailable. "
	default:
		return "No hold recorded. "
	}
}

func (s *Service) pushResumeAdvice(ctx context.Context, a actor.Actor, r stateport.Run) bool {
	if !pushResumable(a, r, s.c.Now()) || checkResumeBranch(r, func() (string, error) {
		return s.adviceDefaultBranch(ctx, r.Repo)
	}) != nil {
		return false
	}
	return s.adviceLatestRun(ctx, r.Repo, r.Ref) == r.ID
}

// A retry is worthwhile only when the first failed step started in the
// second half and there is observed passed work to carry.
func lateFailure(r stateport.Run) bool {
	if !r.Exact || r.Passed == 0 || r.StartedAt == nil || r.FinishedAt == nil || !r.FinishedAt.After(*r.StartedAt) {
		return false
	}
	midpoint := r.StartedAt.Add(r.FinishedAt.Sub(*r.StartedAt) / 2)
	sawFailure := false
	for _, step := range r.Steps {
		if step.Status != stepmodel.StepFailed {
			continue
		}
		if step.StartedAt == nil || !step.StartedAt.After(midpoint) || !step.StartedAt.Before(*r.FinishedAt) {
			return false
		}
		sawFailure = true
	}
	return sawFailure
}

// Latest selection is independent of page cursors/status and includes assisted
// successors. Both successful reads and failures belong to this read's frame.
func (s *Service) adviceLatestRun(ctx context.Context, repo, ref string) string {
	frame := ctx.Value(nextReadKey{}).(*nextRead)
	frame.mu.Lock()
	defer frame.mu.Unlock()
	if frame.latest == nil {
		frame.latest = make(map[nextRefKey]string)
	}
	key := nextRefKey{repo, ref}
	if id, ok := frame.latest[key]; ok {
		return id
	}
	latest, _ := s.latestBranchRun(ctx, repo, ref)
	frame.latest[key] = latest.ID
	return latest.ID
}

// latestBranchRun uses the push-resume selection scope, including assisted runs.
func (s *Service) latestBranchRun(ctx context.Context, repo, ref string) (stateport.Run, error) {
	rows, err := s.c.Runs.Runs(ctx, stateport.RunFilter{Repositories: []string{repo}, Ref: ref, Limit: 1})
	if err != nil {
		return stateport.Run{}, err
	}
	if len(rows) == 0 {
		return stateport.Run{}, nil
	}
	return rows[0], nil
}

func newerRun(id, latest string) string {
	if latest != id {
		return latest
	}
	return ""
}
