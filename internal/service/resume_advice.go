package service

import (
	"context"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Detail and terminal waits use timing only for an available push-resume.
func (s *Service) failurePushPermissions(ctx context.Context, a actor.Actor, r stateport.Run, p *nextPermissions) {
	p.failurePush = p.push && r.Failed > 0
	if !p.failurePush || p.savedPatch || p.newer != "" || !pushResumeCandidate(a, r) {
		return
	}
	midpoint, ok := lateFailureMidpoint(r)
	if !ok {
		return
	}
	starts := stepmodel.FailedStepStarts(r.Steps)
	if len(r.Steps) == 0 {
		// A wait or event has only the run summary.
		var err error
		starts, err = s.c.Runs.FailedStepStarts(ctx, r.ID)
		if err != nil {
			return
		}
	}
	if lateFailure(starts, midpoint, *r.FinishedAt) && checkResumeBranch(r, func() (string, error) {
		return s.adviceDefaultBranch(ctx, r.Repo)
	}) == nil && s.adviceLatestRun(ctx, r.Repo, r.Ref) == r.ID {
		p.resumePush, p.resumeFinishing = s.resumeAdviceAvailability(ctx, r)
	}
}

// Advice keeps the short line; the push receipt also says the push runs in full.
func (s *Service) resumeAdviceAvailability(ctx context.Context, r stateport.Run) (bool, string) {
	available, finishing := s.resumeAvailability(ctx, r)
	if finishing == 0 {
		return available, ""
	}
	return false, fmt.Sprintf("run is still finishing; resume possible in about %d s", finishing)
}

func failedRunAdvice(r stateport.Run, counts *model.HoldCounts, next *stepmodel.NextStep) string {
	if next.Name == "run_patch" || next.Message == "newer run" {
		return ""
	}
	prefix := failedRunAdvicePrefix(r.Origin, counts)
	switch next.Before {
	case stepmodel.BeforeResumeFinishing:
		return ""
	case "fix_commit_push":
		if authorCommitFailure(r) {
			return prefix + next.Message
		}
		return prefix + "Fix and push with -o oberth.run=1."
	case "push_full_run":
		if next.Message != "" {
			return prefix + next.Message
		}
		return prefix + "Fix and push with -o oberth.run=1."
	case "push_resume":
		return fmt.Sprintf("%sFix and push with -o oberth.resume=1 to retry about %d of %d steps.", prefix, r.Total-r.Passed, r.Total)
	case "ask_operator":
		return prefix + next.Message
	}
	switch next.Name {
	case "run_rerun":
		return prefix + "Rerun for a full unassisted run."
	case "run_logs":
		return prefix + "Read the run logs."
	default:
		return prefix + "Review the run details."
	}
}

func failedRunAdvicePrefix(origin model.RunOrigin, counts *model.HoldCounts) string {
	if origin.Resumed() {
		return "Assisted run failed. "
	}
	if counts != nil {
		if counts.ExecPatchOrResume > 0 || counts.Resumed > 0 {
			return "Assisted run failed. "
		}
		if counts.Offered > 0 || counts.Opened > 0 {
			return "Hold ended without a resume. "
		}
	}
	switch {
	case origin.Assisted:
		return "Assisted run failed. "
	case origin.AssistanceExclusion.Reason == model.AssistanceHeld, origin.AssistanceExclusion.Reason == model.AssistanceHoldExpired:
		return "Hold ended without a resume. "
	case origin.HoldExcluded:
		return "Hold outcome unavailable. "
	default:
		return "No hold recorded. "
	}
}

// Read failure timings only when the run has passed work to carry and a
// complete interval in which the midpoint can be calculated.
func lateFailureMidpoint(r stateport.Run) (time.Time, bool) {
	if !r.Exact || r.Passed == 0 || r.StartedAt == nil || r.FinishedAt == nil || !r.FinishedAt.After(*r.StartedAt) {
		return time.Time{}, false
	}
	return r.StartedAt.Add(r.FinishedAt.Sub(*r.StartedAt) / 2), true
}

func lateFailure(starts []*time.Time, midpoint, finished time.Time) bool {
	for _, start := range starts {
		if start == nil || !start.After(midpoint) || !start.Before(finished) {
			return false
		}
	}
	return len(starts) > 0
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
