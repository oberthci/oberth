package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type ResumeRequest struct {
	Run        stateport.Run
	Actor      actor.Actor
	ID, Commit string
}
type resumeStarter interface {
	ResumeRun(context.Context, ResumeRequest) (apicontract.ResumeResult, error)
}
type resumeAncestry interface {
	ResumeAncestor(context.Context, string, string, string) (bool, error)
}

func resumeRefusal(reason string) error {
	return publicerr.New(publicerr.InvalidTransition, reason, "Push the fix with -o oberth.run=1 for a full unassisted run.", nil)
}

func (s *Service) PrepareRunResume(ctx context.Context, c apicontract.Caller, q apicontract.RunResumeArgs) (apicontract.Call[apicontract.ResumeResult], error) {
	if q.Flake && (q.Patch != "" || q.Commit != "") {
		return nil, bad("flake")
	}
	if _, err := s.allow(ctx, c.Actor, "run_resume"); err != nil {
		return nil, err
	}
	c, err := holdAgentCaller(c, q.Agent)
	if err != nil {
		return nil, err
	}
	call := func(ctx context.Context) (apicontract.ResumeResult, error) {
		return s.resume(holdCallerContext(ctx, c), c.Actor, q)
	}
	if q.Commit != "" {
		// A commit resume admits the fix and streams its checkout to the hold
		// helper: it keeps the tool's deadline, not the 10-second read budget.
		return call, nil
	}
	return bounded(call), nil
}

func (s *Service) resume(ctx context.Context, a actor.Actor, q apicontract.RunResumeArgs) (apicontract.ResumeResult, error) {
	var out apicontract.ResumeResult
	a, r, err := s.prepareAction(ctx, a, runAction{ID: q.ID}, "run_resume")
	if err != nil {
		return out, err
	}
	if err = resumeToolPolicy(a, r); err != nil {
		return out, err
	}
	if !resumableBranch(r) {
		return out, runResumeRefusal(r, "run cannot resume")
	}
	if err = s.resumeBranchPolicy(ctx, r); err != nil {
		return out, err
	}
	if r.Status != stepmodel.RunFailed {
		return s.resumeHeld(ctx, a, r, q)
	}
	latest, err := s.latestBranchRun(ctx, r.Repo, r.Ref)
	if err != nil {
		return out, err
	}
	if newer := newerRun(r.ID, latest.ID); newer != "" {
		return out, publicerr.New(publicerr.InvalidTransition, "Run was superseded by "+newer+".", "Read the newer run with oberth run get "+publicerr.ShellWord(newer)+".", nil)
	}
	if !terminalResumeArgs(q) {
		return out, refuse(terminalResumeRequired)
	}
	if err = s.resumeHead(ctx, r, q.Commit); err != nil {
		return out, err
	}
	d, err := s.Decide(ctx, RefUpdate{ID: "resume:" + s.c.NewID(), Repo: r.Repo, Ref: r.Ref, ObjectSHA: q.Commit, CommitSHA: q.Commit, Actor: a, Run: true})
	if err != nil {
		return out, err
	}
	starter, ok := s.c.Starter.(resumeStarter)
	if !ok {
		return out, refuse(unavailable)
	}
	return starter.ResumeRun(ctx, ResumeRequest{Run: r, Actor: d.Request.Actor, ID: d.Request.ReceiveID, Commit: q.Commit})
}

func (s *Service) resumeHead(ctx context.Context, r stateport.Run, commit string) error {
	return s.checkResumeHead(ctx, r, commit, r.Origin.Resumed())
}

func (s *Service) checkResumeHead(ctx context.Context, r stateport.Run, commit string, allowSame bool) error {
	if (gitport.Revision{Repository: r.Repo, Commit: commit}).Validate() != nil {
		return bad("commit")
	}
	ref, err := s.c.Git.ResolveRef(ctx, r.Repo, r.Ref)
	if err != nil {
		return err
	}
	if ref.CommitSHA != commit || ref.ObjectSHA != commit || commit == *r.CommitSHA && !allowSame {
		return resumeRefusal("fix must be the new branch head")
	}
	ancestry, ok := s.c.Git.(resumeAncestry)
	if !ok {
		return refuse(unavailable)
	}
	yes, err := ancestry.ResumeAncestor(ctx, r.Repo, *r.CommitSHA, commit)
	if err != nil {
		return err
	}
	if !yes {
		return resumeRefusal("fix must descend from the failed commit")
	}
	return nil
}

func resumableBranch(r stateport.Run) bool {
	phase := r.Status == stepmodel.RunFailed || (r.Status == stepmodel.RunQueued || r.Status == stepmodel.RunRunning) && r.Origin.AssistRequested
	return strings.HasPrefix(r.Ref, "refs/heads/") && r.Origin.ScheduleEntry == "" && phase && r.Origin.Trigger == model.TriggerBranch && !r.Release && r.CommitSHA != nil
}

func terminalResumeArgs(q apicontract.RunResumeArgs) bool {
	return !q.Flake && q.FromStep == "" && q.Step == "" && q.PodUID == "" && q.HoldGeneration == 0 && q.Note == "" && q.Patch == ""
}

func resumePolicy(a actor.Actor, r stateport.Run) error {
	if err := actionPolicy(a, r); err != nil {
		return err
	}
	return defaultHoldPolicy(a, r)
}

// resumeBranchPolicy uses the current default ref, including for administrators.
func (s *Service) resumeBranchPolicy(ctx context.Context, r stateport.Run) error {
	return checkResumeBranch(r, func() (string, error) { return s.c.Source.DefaultBranch(ctx, r.Repo) })
}

func checkResumeBranch(r stateport.Run, currentDefault func() (string, error)) error {
	branch, err := currentDefault()
	if err != nil {
		return err
	}
	if branch == r.Ref {
		return runResumeRefusal(r, "default branch cannot resume")
	}
	return nil
}

func resumeToolPolicy(a actor.Actor, r stateport.Run) error {
	if a.PushOnly() && terminal(r.Status) {
		return publicerr.New(publicerr.Forbidden, "Terminal API retry is unavailable.", "Only if advised by run_get: git push oberth HEAD -o oberth.resume=1 or git push oberth HEAD -o oberth.run=1.", nil)
	}
	if err := pushHoldPolicy(a, r); err != nil {
		return err
	}
	return resumePolicy(a, r)
}
