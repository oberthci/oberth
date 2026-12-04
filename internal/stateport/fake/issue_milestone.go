package fake

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"time"
)

func (m *runMemory) milestoneAccess(a stateport.Action, id *int64) error {
	if id == nil || *id == 0 {
		return nil
	}
	parent, found := m.issues[*id]
	if !found || !a.AllowsIssueUpstream(parent.Upstream) {
		return runProblem(publicerr.NotFound)
	}
	return nil
}

func (m *runMemory) checkMilestone(v model.Issue) error {
	hasMilestones := false
	for _, child := range m.issues {
		if child.Milestone == nil || *child.Milestone != v.ID {
			continue
		}
		hasMilestones = hasMilestones || child.Kind == model.IssueMilestone
		if err := child.ValidateMilestoneLink(v, false); err != nil {
			return err
		}
	}
	if v.Milestone == nil {
		return nil
	}
	parent, found := m.issues[*v.Milestone]
	if !found {
		return runProblem(publicerr.NotFound)
	}
	return v.ValidateMilestoneLink(parent, hasMilestones)
}

func (m *runMemory) inMilestone(v model.Issue, id int64) bool {
	if v.Milestone == nil {
		return false
	}
	if *v.Milestone == id {
		return true
	}
	parent := m.issues[*v.Milestone]
	return parent.Kind == model.IssueMilestone && parent.Milestone != nil && *parent.Milestone == id
}

func (m *runMemory) milestoneTransition(v model.Issue, action string) error {
	if action == "ReopenIssue" {
		v.State = model.IssueOpen
		return m.checkMilestone(v)
	}
	if v.Kind != model.IssueMilestone {
		return nil
	}
	for _, child := range m.issues {
		if action == "CloseIssue" && child.State == model.IssueOpen && m.inMilestone(child, v.ID) {
			return publicerr.New(publicerr.Conflict, "milestone has open issues", "Close or move the open issues first.", nil)
		}
		if action == "DeleteIssue" && child.Milestone != nil && *child.Milestone == v.ID {
			return publicerr.New(publicerr.Conflict, "milestone has issues", "Move or unlink its issues first.", nil)
		}
	}
	return nil
}

func (m *runMemory) editIssue(v model.Issue, p model.IssuePatch, a stateport.Action, now time.Time) (model.Issue, error) {
	v = v.Clone()
	if p.ExpectedRevision != nil && *p.ExpectedRevision != v.Revision {
		return v, runProblem(publicerr.Conflict)
	}
	if locked(v, a.Actor, now) {
		return v, runProblem(publicerr.Conflict)
	}
	if err := m.milestoneAccess(a, p.Milestone); err != nil {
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
	v.Revision++
	v.UpdatedAt = now
	if v.Lock != nil && v.Lock.Owner == a.Actor {
		v.Lock.ExpiresAt = now.Add(5 * time.Minute)
	}

	return v, nil
}

func (m *runMemory) inWorkspace(v model.Issue, q model.IssueFilter) bool {
	return (!q.ExcludeMilestones || v.Kind != model.IssueMilestone) &&
		(!q.Unassigned || v.Milestone == nil) && (q.Milestone == 0 || m.inMilestone(v, q.Milestone))
}
