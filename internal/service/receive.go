package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// NonReleaseTagReason explains why an ordinary tag started CI.
const NonReleaseTagReason = "not a release version; ran CI"

// Decide applies receive policy before wiring prepares in the quarantine-bound gate.
// The update supplies exact object/peeled commit identities from source delivery.
func (s *Service) Decide(ctx context.Context, e RefUpdate) (Decision, error) {
	a, repo, policy, err := s.refPush(ctx, e.Actor, e.Repo, e.Ref)
	if err != nil {
		return Decision{}, err
	}
	d := Decision{Request: model.CIRequest{ReceiveID: e.ID, Repo: repo.Canonical, Ref: e.Ref, PreviousSHA: e.PreviousSHA, ObjectSHA: e.ObjectSHA, Actor: a, Trigger: model.TriggerBranch}, Action: "run", Message: reasonQueued}
	if e.ID == "" {
		return d, bad("receive_id")
	}
	if e.ObjectSHA == "" {
		d.Action = "deleted"
		d.Message = reasonDeleted
		d.Deletion = &stateport.BranchDeletion{Request: d.Request, Publication: model.Publication{ID: "deletion:" + e.ID + ":" + e.Ref, Repo: repo.Canonical, Ref: e.Ref, Actor: a.Identity, PreviousSHA: new(e.PreviousSHA)}}
		return d, nil
	}
	return s.runDecision(ctx, receiveDecision{repo, e, policy, d})
}

type receiveDecision struct {
	repo stateport.Repository
	e    RefUpdate
	p    KeyPolicy
	d    Decision
}

func (s *Service) runDecision(ctx context.Context, input receiveDecision) (Decision, error) {
	repo, e, p, d := input.repo, input.e, input.p, input.d
	ref := gitport.Ref{Name: e.Ref, ObjectSHA: e.ObjectSHA, CommitSHA: e.CommitSHA}
	if ref.Validate() != nil || e.CommitSHA == "" {
		return d, bad("ref/object_sha/commit_sha")
	}
	d.Request.CommitSHA = &e.CommitSHA
	if strings.HasPrefix(e.Ref, "refs/tags/") {
		d.Request.Trigger = model.TriggerTag
		if IsReleaseTag(e.Ref) {
			head, err := s.c.Git.ReleaseTag(ctx, repo, ref)
			if err != nil {
				return d, err
			}
			d.Release, d.ReleaseHead = true, head
		} else {
			d.Message = NonReleaseTagReason
		}
	} else if p.Agent && !e.Run && !e.Resume {
		d.Action = "parked"
		d.Message = reasonParked
	}
	if e.Resume && d.Action == "run" {
		d.Resume, d.ResumeReason = s.pushResume(ctx, d.Request)
	}
	return d, nil
}

// IsReleaseTag classifies release refs for receive, inspection and reruns.
func IsReleaseTag(ref string) bool {
	version, ok := strings.CutPrefix(ref, "refs/tags/")
	return ok && workflowpolicy.IsReleaseVersion(version)
}

// Accept records the authorized, sealed batch and its observations in one store fact.
// Structural admission/receipt validation belongs to storage; policy is decided before sealing.
func (s *Service) Accept(ctx context.Context, b stateport.BatchAcceptance) (stateport.AcceptanceResult, error) {
	if s.ctx.Err() != nil {
		return stateport.AcceptanceResult{}, refuse(unavailable)
	}
	b.Runs = slices.Clone(b.Runs)
	b.Events = slices.Clone(b.Events)
	for i, a := range b.Runs {
		b.Runs[i] = s.acceptance(a)
	}
	result, err := s.c.Runs.AcceptBatch(ctx, b)
	if err == nil && result.Fresh {
		s.stopDeleted(result.Stops)
		for _, d := range b.Deletions {
			s.schedule(d.Publication.ID, nil)
		}
	}
	return result, err
}

func (s *Service) acceptance(a stateport.Acceptance) stateport.Acceptance {
	id, message, kind := "", reasonQueued, model.EventRunUpdated
	if a.Prepared != nil {
		id = a.Prepared.View().RunID
	} else if a.Rejected != nil {
		id, message, kind = a.Rejected.ID, stateport.ReasonAdmission, model.EventRunFinished
	}
	details, _ := json.Marshal(map[string]any{
		"receive_id": a.Request.ReceiveID, "repo": a.Request.Repo, "ref": a.Request.Ref,
		"previous_sha": a.Request.PreviousSHA, "object_sha": a.Request.ObjectSHA,
		"commit_sha": a.Request.CommitSHA, "trigger": a.Request.Trigger,
		"assist": a.Request.Assist, "schedule_entry": a.Request.ScheduleEntry, "rerun_of": a.RerunOf,
	})
	a.Actions = append(slices.Clone(a.Actions), model.AuditAction{Actor: a.Request.Actor.Identity, Action: "run.request", ResourceType: "run", ResourceID: id, Details: string(details)})
	r := stateport.Run{RunSummary: stepmodel.RunSummary{ID: id, Repo: a.Request.Repo, Ref: a.Request.Ref, ObjectSHA: a.Request.ObjectSHA, CommitSHA: a.Request.CommitSHA}}
	a.Events = append(slices.Clone(a.Events), s.event(r, kind, message, "accept"))
	return a
}

// refPush is the check every push to a ref meets: the push action's authority,
// the repository scope and the key policy. Receive and hold repairs that reach
// a secret step share it.
func (s *Service) refPush(ctx context.Context, caller actor.Actor, selector, ref string) (actor.Actor, stateport.Repository, KeyPolicy, error) {
	action := "push"
	if strings.HasPrefix(ref, "refs/tags/") {
		action = "push_tag"
	}
	a, err := s.allow(ctx, caller, action)
	if err != nil {
		return actor.Actor{}, stateport.Repository{}, KeyPolicy{}, err
	}
	repo, err := s.resolveRepo(ctx, a, selector)
	if err != nil {
		return actor.Actor{}, stateport.Repository{}, KeyPolicy{}, err
	}
	policy, err := s.pushPolicy(ctx, a, repo, pushRef{ref, func() (string, error) { return s.c.Source.DefaultBranch(ctx, repo.Canonical) }})
	return a, repo, policy, err
}

// pushPolicy is the common side-effect-free permission check for receive and advice.
type pushRef struct {
	ref            string
	currentDefault func() (string, error)
}

func (s *Service) pushPolicy(ctx context.Context, a actor.Actor, repo stateport.Repository, target pushRef) (KeyPolicy, error) {
	if repo.Archived {
		return KeyPolicy{}, archivedRepository(repo.Canonical)
	}
	policy, err := s.c.Authority.KeyPolicy(ctx, a)
	if err == nil {
		err = checkAgentPush(policy, target.ref, target.currentDefault)
	}
	return policy, err
}

func (s *Service) pushAllowed(ctx context.Context, a actor.Actor, run stateport.Run) bool {
	repo, err := s.resolveRepo(ctx, a, run.Repo)
	if err != nil {
		return false
	}
	_, err = s.pushPolicy(ctx, a, repo, pushRef{run.Ref, func() (string, error) { return s.adviceDefaultBranch(ctx, run.Repo) }})
	return err == nil
}

func checkAgentPush(policy KeyPolicy, ref string, currentDefault func() (string, error)) error {
	if !policy.Agent {
		return nil
	}
	defaultRef, err := currentDefault()
	if err != nil {
		return err
	}
	if ref == defaultRef {
		return refuse(promoteRequired)
	}
	return nil
}
