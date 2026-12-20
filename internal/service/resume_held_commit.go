package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type heldCommitPreparer interface {
	PrepareHeldCommit(context.Context, ResumeRequest) ([]sourcecontract.Binding, error)
}

func (s *Service) heldCommitHead(ctx context.Context, caller actor.Actor, r stateport.Run, commit string) (actor.Actor, error) {
	a, _, _, err := s.refPush(ctx, caller, r.Repo, r.Ref)
	if err != nil {
		return a, err
	}
	if err = s.checkResumeHead(ctx, r, commit, false); err != nil {
		return a, err
	}
	heads, err := s.c.Runs.ReceivedHeads(ctx, stateport.ReceivedRef{Repo: r.Repo, Ref: r.Ref, ObjectSHA: commit})
	if err != nil {
		return a, err
	}
	if len(heads) == 0 {
		return a, heldResumeRefusal("fix has no delivered push", remedyHoldCommit)
	}
	latest, err := s.latestBranchRun(ctx, r.Repo, r.Ref)
	if err == nil && newerRun(r.ID, latest.ID) != "" {
		err = heldResumeRefusal("a newer run superseded this hold", remedyHoldCommit)
	}
	return a, err
}

func (a *heldResumeAttempt) prepareCommit(ctx context.Context, r stateport.Run, fix string, q *HoldResumption) error {
	if fix == "" {
		return nil
	}
	caller, err := a.service.heldCommitHead(ctx, a.caller, r, fix)
	if err != nil {
		return err
	}
	p, ok := a.service.c.Starter.(heldCommitPreparer)
	if !ok {
		return refuse(unavailable)
	}
	bindings, err := p.PrepareHeldCommit(ctx, ResumeRequest{Run: r, Actor: caller, ID: "resume:" + a.service.c.NewID(), Commit: fix})
	if err != nil {
		return err
	}
	for _, binding := range bindings {
		if binding.Descriptor.Kind != sourcecontract.Main {
			continue
		}
		if binding.Revision.Commit != fix || binding.Revision.Repository != r.Repo {
			return heldResumeRefusal("admission returned a different checkout", remedyHoldCommit)
		}
		q.CommitSource = append(q.CommitSource, binding)
	}
	if len(q.CommitSource) == 0 {
		return heldResumeRefusal("hold has no delivered source", remedyHoldCommit)
	}
	a.fixSHA = fix
	q.CommitDispatch = func(ctx context.Context, patch stateport.AssistCycleChange) error {
		a.intent.Cycle.FixSHA = fix
		a.intent.Cycle.Patch = patch.Patch
		a.intent.Cycle.BeforeDigest, a.intent.Cycle.AfterDigest = patch.BeforeDigest, patch.AfterDigest
		a.intent.Cycle.PassedBeforePatch, a.intent.Cycle.PrePatchInFlight = patch.PassedBeforePatch, patch.PrePatchInFlight
		return a.dispatch(ctx)
	}
	return nil
}
