package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Advice consumes permission facts; the action owners still enforce them at
// execution. Unknown authority yields a scoped read, never an authorization probe.
type nextPermissions struct {
	push, resume, rerun, promote, patch, pushOnly bool
	newer                                         string
	savedPatch                                    bool
	patchUnavailable                              string
}

func (s *Service) nextAuthority(ctx context.Context, a actor.Actor, r stateport.Run, v stepmodel.RunSummary) nextPermissions {
	// Synchronous wait snapshots also compute advice outside authorizedRead.
	if _, ok := ctx.Value(nextReadKey{}).(*nextRead); !ok {
		ctx = withNextRead(ctx, "run_wait")
	}
	var latest string
	if r.Status == stepmodel.RunFailed && r.Failure != nil && r.Failure.Class == stepmodel.FailureAuthor && resumableBranch(r) && r.HasAdmission {
		latest = s.adviceLatestRun(ctx, r.Repo, r.Ref)
	}
	p := nextPermissions{newer: newerRun(r.ID, latest)}
	if !ctx.Value(nextReadKey{}).(*nextRead).single {
		return p
	}
	advice := s.actionAdvice(ctx, a, r, v)
	advice.newer = p.newer
	advice.resume = advice.resume && latest == r.ID && (!a.PushOnly() || pushResumable(a, r, s.c.Now()))
	return advice
}

func (s *Service) actionAdvice(ctx context.Context, a actor.Actor, r stateport.Run, v stepmodel.RunSummary) nextPermissions {
	p := nextPermissions{patch: holdToolPolicy(a, r) == nil, pushOnly: a.PushOnly()}
	if !terminal(r.Status) {
		return p
	}
	if p.patch {
		p.savedPatch, p.patchUnavailable = s.savedPatchAdvice(ctx, a, r, v.AssistPatch)
	}
	repo, err := s.resolveRepo(ctx, a, r.Repo)
	if err != nil || repo.Archived {
		return p
	}
	p.push = s.advicePush(ctx, a, r)
	p.resume = p.push && nextResume(r) && resumePolicy(a, r) == nil && checkResumeBranch(r, func() (string, error) {
		return s.adviceDefaultBranch(ctx, r.Repo)
	}) == nil
	p.rerun = s.adviceRerun(ctx, a, r)
	if r.Status == stepmodel.RunPassed && !r.Origin.HasAssistance() && nextPromotion(r) {
		head, _, err := s.advicePromotionPolicy(ctx, a, r.Repo, *r.CommitSHA)
		p.promote = err == nil && head.CommitSHA != *r.CommitSHA
	}
	return p
}

func (s *Service) advicePush(ctx context.Context, a actor.Actor, r stateport.Run) bool {
	if !strings.HasPrefix(r.Ref, "refs/heads/") {
		return false
	}
	failure := r.Status == stepmodel.RunFailed && r.Failure != nil && r.Failure.Class == stepmodel.FailureAuthor
	patch := r.Status == stepmodel.RunPassed && r.Origin.HasAssistance() && !r.Origin.Resumed()
	if !failure && !patch {
		return false
	}
	return s.pushAllowed(ctx, a, r)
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

// Probe the same local read as run_patch, including checkpoint and secret checks.
// A list never calls this; a single-run view does not promise unreadable bytes.
func (s *Service) savedPatchAdvice(ctx context.Context, a actor.Actor, r stateport.Run, expected *stepmodel.AssistPatch) (bool, string) {
	if expected == nil || expected.State != "sealed" {
		return false, ""
	}
	ctx, cancel := context.WithDeadline(ctx, ctx.Value(nextReadKey{}).(*nextRead).deadline)
	defer cancel()
	read, err := s.PrepareRunPatch(ctx, apicontract.Caller{Actor: a}, apicontract.RunPatchArgs{ID: r.ID, MaxBytes: 1})
	var patch apicontract.RunPatch
	if err == nil {
		patch, err = read(ctx)
	}
	if err != nil {
		reason := publicerr.Classify(err).Reason()
		if reason == stateport.AssistPatchExpired || reason == stateport.AssistPatchSourceGone {
			return false, reason
		}
		return false, stateport.AssistPatchUnavailable
	}
	if !patch.Available || patch.SHA256 != expected.PatchDigest || patch.Version != expected.Version {
		return false, stateport.AssistPatchUnavailable
	}
	return true, ""
}
