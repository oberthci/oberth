package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
)

func (m *runMemory) milestoneAccess(a stateport.Action, ids []int64) error {
	for _, id := range ids {
		parent, found := m.issues[id]
		if !found || !a.AllowsIssueUpstream(parent.Upstream) {
			return runProblem(publicerr.NotFound)
		}
	}
	return nil
}

func (m *runMemory) checkMilestone(v model.Issue) error {
	hasMilestones := false
	for _, child := range m.issues {
		if !slices.Contains(child.Milestones, v.ID) {
			continue
		}
		hasMilestones = hasMilestones || child.Kind == model.IssueMilestone
		if err := child.ValidateMilestoneLink(v, false); err != nil {
			return err
		}
	}
	for _, id := range v.Milestones {
		parent, found := m.issues[id]
		if !found {
			return runProblem(publicerr.NotFound)
		}
		if err := v.ValidateMilestoneLink(parent, hasMilestones); err != nil {
			return err
		}
	}
	return nil
}

func (m *runMemory) inMilestone(v model.Issue, id int64) bool {
	for _, member := range v.Milestones {
		if member == id {
			return true
		}
		parent := m.issues[member]
		if parent.Kind == model.IssueMilestone && slices.Contains(parent.Milestones, id) {
			return true
		}
	}
	return false
}

func (m *runMemory) milestoneTransition(v model.Issue, action string) error {
	if v.Kind != model.IssueMilestone {
		return nil
	}
	for _, child := range m.issues {
		if action == "DeleteIssue" && slices.Contains(child.Milestones, v.ID) {
			return publicerr.New(publicerr.Conflict, "milestone has issues", "Move or unlink its issues first.", nil)
		}
	}
	return nil
}

func (m *runMemory) editIssue(ctx context.Context, v model.Issue, p model.IssuePatch, a stateport.Action) (model.Issue, error) {
	now := m.now
	v = v.Clone()
	if !p.Matches(v) {
		return v, runProblem(publicerr.Conflict)
	}
	if err := a.CheckVerificationOptIn(v, p); err != nil {
		return v, err
	}
	observed := m.withIssueWork(ctx, v, stateport.IssueScope{Global: true}, now)
	if err := a.CheckIssueClaim(observed, now); err != nil {
		return v, err
	}
	if err := m.milestoneAccess(a, p.AddedMilestones()); err != nil {
		return v, err
	}
	graphChanged := p.ChangesMilestone(v)
	v, err := p.ApplyWorkspace(patchIssue(v, p))
	if err != nil {
		return v, err
	}
	if graphChanged {
		if err := m.checkMilestone(v); err != nil {
			return v, err
		}
	}
	if v.Title == "" {
		return v, runProblem(publicerr.InvalidInput)
	}
	if err := m.verifyRelease(&v, p.Verification, a); err != nil {
		return v, err
	}
	return m.finishIssueEdit(v, p, a)
}

func (m *runMemory) verifyRelease(v *model.Issue, verdict string, a stateport.Action) error {
	fix := v.AwaitingVerification
	pushed := verdict == "confirm" && fix != nil && m.pushed(v.Repo, fix.SHA, a.Actor, false)
	if err := v.VerifyRelease(verdict, a.Actor, m.now, pushed); err != nil {
		return err
	}
	if verdict == "confirm" && v.Release(m.now) {
		return m.appendEvents(a.LeaseEvent(*v, model.EventIssueReleased))
	}
	return nil
}

func (m *runMemory) finishIssueEdit(v model.Issue, p model.IssuePatch, a stateport.Action) (model.Issue, error) {
	now := m.now
	if jsonValue(v) == jsonValue(m.issues[v.ID]) {
		if !a.RenewLease(&v, now) {
			return m.closeUnchangedIssueLink(v, p, a)
		}
		a.LeaseOnly(model.EventIssueLeased)
	} else {
		v.Revision++
		v.UpdatedAt = now
		a.RenewLease(&v, now)
	}
	if a.CanRenewLease(v.Lock) {
		m.renewIssueLease(v.Lock.Session(), now, v.Lock.SessionRef)
	}
	return v, nil
}

func (m *runMemory) inWorkspace(v model.Issue, q model.IssueFilter) bool {
	if q.Unassigned && len(v.Milestones) > 0 {
		return false
	}
	ids := q.MilestoneIDs()
	if len(ids) == 0 {
		return true
	}
	for _, id := range ids {
		if id == 0 && len(v.Milestones) == 0 || id > 0 && m.inMilestone(v, id) {
			return true
		}
	}
	return false
}
