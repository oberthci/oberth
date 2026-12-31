package service

import (
	"context"
	"errors"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type runAction struct {
	ID, Reason, What string
	SupersededBy     string
	Force            bool
}

func (s *Service) prepareAction(ctx context.Context, a actor.Actor, q runAction, name string) (actor.Actor, stateport.Run, error) {
	a, err := s.allow(ctx, a, name)
	if err != nil {
		return a, stateport.Run{}, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID})
	return a, r, err
}
func actionPolicy(a actor.Actor, r stateport.Run) error {
	branch := r.Origin.Trigger == model.TriggerBranch && strings.HasPrefix(r.Ref, "refs/heads/") && !r.Release
	if !a.Admin && !branch {
		return refuse(forbidden)
	}
	return nil
}
func (s *Service) prepareCancelRun(ctx context.Context, a actor.Actor, id string) (actor.Actor, stateport.Run, error) {
	a, r, err := s.prepareAction(ctx, a, runAction{ID: id}, "run_cancel")
	if err == nil {
		err = pushRunActionPolicy(a, r)
	}
	if err == nil {
		err = actionPolicy(a, r)
	}
	return a, r, err
}

func (s *Service) recheckCancelAuthority(ctx context.Context, a actor.Actor) (actor.Actor, error) {
	current, err := s.allow(ctx, a, "run_cancel")
	if err == nil && !sameReadAuthority(a, current) {
		err = refuse(forbidden)
	}
	return current, err
}

func (s *Service) prepareCancel(ctx context.Context, a actor.Actor, q runAction) (func(context.Context) (apicontract.Receipt, error), error) {
	a, r, err := s.prepareCancelRun(ctx, a, q.ID)
	if err != nil {
		return nil, err
	}
	if releaseLike(r) && !q.Force {
		return nil, refuse(forceRequired)
	}
	input := stateport.RunCancellation{ID: r.ID, Revision: r.Revision, Terminate: releaseLike(r) || r.Origin.Trigger == model.TriggerPromotion}
	if q.SupersededBy != "" {
		next, err := s.resolveRun(ctx, a, runQuery{ID: q.SupersededBy})
		if err != nil {
			return nil, err
		}
		input.SupersededBy = next.ID
	}
	return bounded(func(ctx context.Context) (apicontract.Receipt, error) {
		current, err := s.recheckCancelAuthority(ctx, a)
		if err != nil {
			return apicontract.Receipt{}, err
		}
		o, err := s.c.Runs.Cancel(ctx, stateport.Action{Actor: current.Identity, Reason: q.Reason}, input)
		if err != nil {
			return apicontract.Receipt{}, err
		}
		effectErr := s.c.Exec.Cancel(ctx, r, o.Value == stateport.ObligationTerminate)
		latest, readErr := s.c.Runs.Run(ctx, r.ID)
		out := cancellationReceipt(r, o.Value, latest.Status)
		return out, errors.Join(effectErr, readErr)
	}), nil
}

func cancellationReceipt(r stateport.Run, mode string, status stepmodel.RunStatus) apicontract.Receipt {
	out := apicontract.Receipt{ID: r.ID, State: string(status)}
	if mode == stateport.ObligationStop && status == stepmodel.RunRunning {
		out.Warning = reasonEscalate
	}
	if releaseLike(r) {
		out.Warning = reasonPartial
	}
	if ns := r.Admission.ResourceNamespace; mode == stateport.ObligationTerminate && ns != "" {
		if out.Warning != "" {
			out.Warning += "\n"
		}
		out.Warning += "Check for leftover resources in namespace " + ns + "."
		if r.Origin.WorkflowName != "" {
			out.Warning += "\nWorkflow: " + r.Origin.WorkflowName
		}
	}
	return out
}

func (s *Service) prepareRerun(ctx context.Context, a actor.Actor, q apicontract.RunRerunArgs) (func(context.Context) (apicontract.Receipt, error), error) {
	a, r, err := s.prepareAction(ctx, a, runAction{ID: q.ID}, "run_rerun")
	if err != nil {
		return nil, err
	}
	if err := s.checkRerun(ctx, a, r, q.ReviewOnly); err != nil {
		return nil, err
	}
	delegated := delegatedReleaseRerun(a, r)
	if err := s.rerunPolicy(ctx, a, r, q.Reason); err != nil {
		return nil, err
	}
	ref, err := s.c.Git.ResolveRef(ctx, r.Repo, r.Ref)
	if err != nil {
		return nil, err
	}
	if ref.ObjectSHA != r.ObjectSHA {
		return nil, refuse(moved)
	}
	if r.Origin.Resumed() {
		q.Assist = new(r.Origin.AssistRequested)
	}
	request := StartRequest{Request: model.CIRequest{ReceiveID: "rerun:" + s.c.NewID(), Repo: r.Repo, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Actor: a, Trigger: r.Origin.Trigger, ScheduleEntry: r.Origin.ScheduleEntry, Assist: q.Assist, ReviewOnly: q.ReviewOnly}, RerunOf: r.ID, Reason: q.Reason}
	return bounded(func(ctx context.Context) (apicontract.Receipt, error) {
		if delegated {
			return s.startDelegatedRerun(ctx, request)
		}
		out, err := s.c.Starter.StartRun(ctx, request)
		if releaseLike(r) {
			if out.Warning != "" {
				out.Warning += "\n"
			}
			out.Warning += reasonRelease
		}
		return out, err
	}), nil
}

func (s *Service) preparePurge(ctx context.Context, a actor.Actor, q runAction) (func(context.Context) (apicontract.Receipt, error), error) {
	a, r, err := s.prepareAction(ctx, a, q, "run_purge")
	if err != nil {
		return nil, err
	}
	if q.What != "logs" {
		return nil, bad("what")
	}
	if strings.TrimSpace(q.Reason) == "" {
		return nil, bad("reason")
	}
	return bounded(func(ctx context.Context) (apicontract.Receipt, error) {
		previous, err := s.c.Runs.PurgeReceipt(ctx, r.ID)
		if err == nil && previous.Completed {
			return apicontract.Receipt{ID: r.ID, State: reasonPurged}, nil
		}
		if err != nil && publicerr.Classify(err).Code() != publicerr.NotFound {
			return apicontract.Receipt{}, err
		}
		action := stateport.Action{Actor: a.Identity, Reason: q.Reason}
		if err := s.c.Logs.PreparePurge(ctx, r, action); err != nil {
			return apicontract.Receipt{}, err
		}
		receipt := "logs:" + r.ID
		if err := s.c.Logs.Purge(ctx, r); err != nil {
			return apicontract.Receipt{}, err
		}
		if err := s.c.Runs.FinishPurge(ctx, action, r.ID, receipt); err != nil {
			return apicontract.Receipt{}, err
		}
		return apicontract.Receipt{ID: r.ID, State: reasonPurged}, nil
	}), nil
}

func (s *Service) prepareCheck(ctx context.Context, a actor.Actor, q CheckRequest) (func(context.Context) (apicontract.RunCheckResult, error), error) {
	a, err := s.allow(ctx, a, "run_check")
	if err != nil {
		return nil, err
	}
	repo, err := s.resolveRepo(ctx, a, q.Request.Repo)
	if err != nil {
		return nil, err
	}
	q.Request.Repo = repo.Canonical
	q.Request.Actor = a
	if q.Request.Ref == "" {
		q.Request.Ref, err = s.c.Source.DefaultBranch(ctx, repo.Canonical)
		if err != nil {
			return nil, err
		}
	}
	return bounded(func(ctx context.Context) (apicontract.RunCheckResult, error) {
		result, err := s.c.Exec.Inspect(ctx, q)
		if result.Findings == nil {
			result.Findings = []apicontract.Finding{}
		}
		if result.Checks == nil {
			result.Checks = []apicontract.Check{}
		}
		return result, err
	}), nil
}

func releaseLike(r stateport.Run) bool { return r.Release || strings.HasPrefix(r.Ref, "refs/tags/") }

// Reproduction is an explicit action, never retry advice. Check all pushes
// by this identity for the commit, even if the selected run was a rerun.
func (s *Service) checkRerun(ctx context.Context, a actor.Actor, r stateport.Run, reviewOnly bool) error {
	if rerunnable(r) {
		if reviewOnly {
			return reviewOnlyRefusal()
		}
		return nil
	}
	if r.Status != stepmodel.RunPassed || r.Origin.Trigger == model.TriggerPromotion {
		return refuse(active)
	}
	if reviewableBranch(r) && (!reviewOnly || r.HasAdmission) {
		pushed, err := s.c.Runs.PushedCommit(ctx, r.Repo, *r.CommitSHA, a.Identity)
		if err != nil {
			return err
		}
		if !pushed {
			return nil
		}
	}
	if reviewOnly {
		return reviewOnlyRefusal()
	}
	return publicerr.New(publicerr.InvalidTransition, "The run is already evidence.", "Select a failed, cancelled or evidence-excluded run.", nil)
}

func reviewOnlyRefusal() error {
	return publicerr.New(publicerr.InvalidTransition, "Review-only rerun unavailable.", "Select a clean passed branch build you did not push, or omit review_only.", nil)
}

func reviewableBranch(r stateport.Run) bool {
	return r.Origin.Trigger == model.TriggerBranch && !r.Release && strings.HasPrefix(r.Ref, "refs/heads/") &&
		r.CommitSHA != nil && *r.CommitSHA != "" && r.Origin.Actor != "" && !optionalWorkflow(r)
}

func rerunnable(r stateport.Run) bool {
	if !terminal(r.Status) || r.Origin.Trigger == model.TriggerPromotion {
		return false
	}
	return r.Status != stepmodel.RunPassed || r.Origin.HasAssistance() || r.Origin.AssistanceExclusion.Reason != "" || !r.Release && r.Origin.Trigger == model.TriggerTag && IsReleaseTag(r.Ref)
}
