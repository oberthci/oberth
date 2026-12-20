package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Advice consumes permission facts; the action owners still enforce them at
// execution. Unknown authority yields a scoped read, never an authorization probe.
type nextPermissions struct {
	push, resume, rerun, promote, patch, pushOnly bool
	newer                                         string
	savedPatch                                    bool
	savedPatchReason                              string
	failureTiming, failurePush, resumePush        bool
}

func (s *Service) nextAuthority(ctx context.Context, a actor.Actor, r stateport.Run, v stepmodel.RunSummary) nextPermissions {
	// Synchronous wait snapshots also compute advice outside authorizedRead.
	if _, ok := ctx.Value(nextReadKey{}).(*nextRead); !ok {
		ctx = withNextRead(ctx, "run_wait")
	}
	frame := ctx.Value(nextReadKey{}).(*nextRead)
	var latest string
	if r.Status == stepmodel.RunFailed && authorFailureForAdvice(r, frame.failureTiming) && resumableBranch(r) && r.HasAdmission {
		latest = s.adviceLatestRun(ctx, r.Repo, r.Ref)
	}
	p := nextPermissions{newer: newerRun(r.ID, latest)}
	if !frame.single {
		return p
	}
	advice := s.actionAdvice(ctx, a, r, v)
	advice.newer = p.newer
	advice.failureTiming = frame.failureTiming
	if r.Status == stepmodel.RunFailed {
		if frame.failureTiming {
			s.failurePushPermissions(ctx, a, r, &advice)
		} else {
			advice.resume = latest == r.ID && s.manualResumeAdvice(ctx, a, r, advice.push)
		}
	}
	return advice
}

func (s *Service) actionAdvice(ctx context.Context, a actor.Actor, r stateport.Run, v stepmodel.RunSummary) nextPermissions {
	p := nextPermissions{patch: holdToolPolicy(a, r) == nil, pushOnly: a.PushOnly()}
	if !terminal(r.Status) {
		return p
	}
	if p.patch {
		p.savedPatch, p.savedPatchReason = s.savedPatchAdvice(r, v.AssistPatch)
	}
	repo, err := s.resolveRepo(ctx, a, r.Repo)
	if err != nil || repo.Archived {
		return p
	}
	p.push = s.advicePush(ctx, a, r)
	p.rerun = s.adviceRerun(ctx, a, r)
	if r.Status == stepmodel.RunPassed && !r.Origin.HasAssistance() && nextPromotion(r) {
		head, _, err := s.advicePromotionPolicy(ctx, a, r.Repo, *r.CommitSHA)
		p.promote = err == nil && head.CommitSHA != *r.CommitSHA
	}
	return p
}

func (s *Service) manualResumeAdvice(ctx context.Context, a actor.Actor, r stateport.Run, push bool) bool {
	return push && nextResume(r) && resumePolicy(a, r) == nil &&
		(!a.PushOnly() || pushResumable(a, r, s.c.Now())) &&
		checkResumeBranch(r, func() (string, error) {
			return s.adviceDefaultBranch(ctx, r.Repo)
		}) == nil
}

func (s *Service) advicePush(ctx context.Context, a actor.Actor, r stateport.Run) bool {
	if !strings.HasPrefix(r.Ref, "refs/heads/") {
		return false
	}
	failure := r.Status == stepmodel.RunFailed && authorFailureForAdvice(r, ctx.Value(nextReadKey{}).(*nextRead).failureTiming)
	patch := r.Status == stepmodel.RunPassed && r.Origin.HasAssistance() && !r.Origin.Resumed()
	if !failure && !patch {
		return false
	}
	return s.pushAllowed(ctx, a, r)
}

func authorFailureForAdvice(r stateport.Run, failureTiming bool) bool {
	if r.Failure != nil {
		return r.Failure.Class == stepmodel.FailureAuthor
	}
	return failureTiming && r.Failed > 0
}

// Delegated release reruns need additional live grants and audit. Advice uses
// the ordinary side-effect-free policy and stays read-only when those are unknown.
func (s *Service) adviceRerun(ctx context.Context, a actor.Actor, r stateport.Run) bool {
	if r.Status != stepmodel.RunPassed && (r.Failure == nil || r.Failure.Class != stepmodel.FailureInfrastructure) {
		return false
	}
	if !rerunnable(r) || actionPolicy(a, r) != nil {
		return false
	}
	ref, err := s.adviceRef(ctx, r.Repo, r.Ref)
	return err == nil && ref.ObjectSHA == r.ObjectSHA
}

// Advice uses the recorded seal and lifetime. Explicit run_patch reads still
// validate checkpoint, source and secret availability before returning bytes.
func (s *Service) savedPatchAdvice(r stateport.Run, expected *stepmodel.AssistPatch) (bool, string) {
	if expected == nil || expected.State != "sealed" || expected.PatchDigest == "" {
		return false, ""
	}
	if r.FinishedAt == nil {
		return false, stateport.AssistPatchUnavailable
	}
	// Lookup snapshots omit history; the summary carries the recorded patch head.
	r.Assistance.Patch.State = expected.State
	if !r.RetainsAssistPatch(s.c.Now()) {
		return false, stateport.AssistPatchExpired
	}
	return true, ""
}
