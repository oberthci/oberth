package service

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
)

func publicIssueError(err error) *publicerr.Error { return publicerr.Classify(err) }
func (s *Service) peopleAction(a actor.Actor, kind, reason, repo string) stateport.Action {
	action := stateport.Action{Actor: a.Identity, Caller: a.Clone(), Reason: reason}
	if strings.HasPrefix(kind, "issue.") {
		created := kind == "issue.created"
		if kind != string(model.EventIssueLeased) && kind != string(model.EventIssueReleased) {
			kind = string(model.EventIssueUpdated)
		}
		summary := strings.ReplaceAll(kind, ".", " ")
		if created {
			summary = "issue created"
		}
		action.Events = []stateport.EventWrite{{Event: model.AgentEvent{Kind: kind, At: s.c.Now(), Repo: repo, Summary: summary}, Dedupe: fmt.Sprintf("%s:%s", kind, s.c.NewID())}}
	}
	return action
}

func (s *Service) issueSessionAction(a actor.Actor, session model.IssueSession, reason, repo string) stateport.Action {
	action := s.peopleAction(a, "issue.updated", reason, repo)
	action.IssueSession = session.ForActor(a.Identity)
	return action
}

// ciIssueEvidence reports whether a finished run moves CI issues: a schedule
// run, a push run of the repository's default branch, or a passing promotion
// run, which is what the default branch becomes. A failed promotion leaves the
// default branch where it was and its promoter sees the failure directly. A
// fast-forward promotion starts no promotion run: its delivered publication
// counts the tested run instead (delivered).
// Other branches and tags, releases included, create, update and close no CI
// issue.
func (s *Service) ciIssueEvidence(ctx context.Context, r stateport.Run, o FinishedRun) (bool, error) {
	if optionalWorkflow(r) {
		notify := r.ScheduleNotify()
		return notify.IssueOnFailure && !r.Origin.HasAssistance() && !r.ScheduleSkipped && (o.Status == stepmodel.RunFailed || o.Status == stepmodel.RunPassed), nil
	}
	if !ciVerdict(r, o) {
		return false, nil
	}
	switch r.Origin.Trigger {
	case model.TriggerSchedule:
		return true, nil
	case model.TriggerPromotion:
		if o.Status != stepmodel.RunPassed {
			return false, nil
		}
	case model.TriggerBranch:
	default:
		return false, nil
	}
	ref, err := s.c.Source.DefaultBranch(ctx, r.Repo)
	return err == nil && r.Ref == ref, err
}

// ciVerdict is an unassisted pass or author failure that Oberth did not cut short.
func ciVerdict(r stateport.Run, o FinishedRun) bool {
	if r.Origin.HasAssistance() || o.Status != stepmodel.RunPassed && o.Status != stepmodel.RunFailed {
		return false
	}
	if o.Reason == stateport.ReasonRestart {
		return false
	}
	return o.Failure == nil || o.Failure.Class == stepmodel.FailureAuthor
}

func (p People) validate() error {
	ports := []any{p.Issues, p.Enrollment, p.Grants, p.Publication, p.Cluster, p.Administration, p.Admin, p.Issuer, p.Backup, p.Random, p.Schedules}
	present := 0
	for _, port := range ports {
		if port != nil {
			present++
		}
	}
	if present == 0 && p.BackupAccount == "" {
		return nil
	}
	if present != len(ports) || p.CAPin == "" || p.PublicURL == "" {
		return refuse(unavailable)
	}
	return p.BackupOptions.Validate()
}
func (s *Service) peopleAllow(ctx context.Context, a actor.Actor, action string) (actor.Actor, error) {
	current, err := s.allow(ctx, a, action)
	if err != nil {
		return current, err
	}
	if s.c.People.Issuer == nil {
		return actor.Actor{}, refuse(unavailable)
	}
	return current, nil
}

func publicScope(scope []string) []string { return append([]string{}, scope...) }

// Scoped bridge calls attribute issue writes to the authenticated booking.
func agentIssueLabel(c apicontract.Caller, agent, host string) (string, string) {
	if c.AgentLease.ID != "" {
		return c.Agent, c.Host
	}
	return agent, host
}

func issueSessionError(agent, host string) error {
	if !(model.IssueSession{Agent: agent, Host: host}).Valid() {
		return bad("session label")
	}
	return nil
}

// Public lease observations expose only mappings inside the reader's repository scope.
func publicIssueLease(v model.Issue, a actor.Actor) model.Issue {
	v.Lock = publicLeaseLock(v.Lock, a)
	v.LastWorker = publicLeaseLock(v.LastWorker, a)
	return v
}
func publicLeaseLock(lock *model.IssueLock, a actor.Actor) *model.IssueLock {
	if lock == nil {
		return nil
	}
	lock = lock.Clone()
	lock.SessionRef = ""
	lock.Repos = slices.DeleteFunc(lock.Repos, func(repo string) bool { return !a.CanTouchRepository(repo) })
	lock.Branches = slices.DeleteFunc(lock.Branches, func(branch string) bool {
		repo, _, qualified := strings.Cut(branch, ":")
		return qualified && !a.CanTouchRepository(repo)
	})
	return lock
}

func (s *Service) issueLeaseMappings(ctx context.Context, a actor.Actor, q apicontract.IssueLockArgs) (apicontract.IssueLockArgs, error) {
	q.Repos = slices.Clone(q.Repos)
	q.Branches = slices.Clone(q.Branches)
	if len(q.Repos)+len(q.Branches) > 8 {
		return q, bad("lease mappings")
	}
	for i, repo := range q.Repos {
		r, err := s.resolveRepo(ctx, a, repo)
		if err != nil {
			return q, err
		}
		q.Repos[i] = r.Canonical
	}
	for i, branch := range q.Branches {
		repo, ref, qualified := strings.Cut(branch, ":")
		if qualified {
			r, err := s.resolveRepo(ctx, a, repo)
			if err != nil {
				return q, err
			}
			repo = r.Canonical
		} else {
			ref = branch
		}
		ref = strings.TrimPrefix(ref, "refs/heads/")
		if !validLeaseBranch(ref) {
			return q, bad("lease branch")
		}
		if qualified {
			q.Branches[i] = repo + ":" + ref
		} else {
			q.Branches[i] = ref
		}
	}
	return q, nil
}

func validLeaseBranch(ref string) bool {
	return ref != "" && len(ref) <= 255 && !strings.ContainsAny(ref, " :\t\r\n") && !strings.HasPrefix(ref, "refs/")
}
