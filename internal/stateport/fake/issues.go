package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (m *runMemory) projectCI(r stateport.Run, now time.Time) error {
	if r.Origin.HasAssistance() || !runTerminal(r) {
		return runProblem(publicerr.Conflict)
	}
	if r.ScheduleSkipped || r.Status == stepmodel.RunCancelled && r.ScheduleNotify().IssueOnFailure {
		return nil
	}
	if seq, ok := m.ciSequences[r.Repo+"\x00"+r.CIProjectionKey()]; ok && seq >= r.Sequence {
		return nil
	}
	return m.recordProjection(r, now)
}

// projectPublished makes a delivered publication's passing run the CI result
// of the published ref, ordered right after the runs that existed when its
// first push attempt started.
func (m *runMemory) projectPublished(p model.Publication, now time.Time) error {
	r, ok := m.runs[p.RunID]
	if !ok {
		return runProblem(publicerr.NotFound)
	}
	if r.Status != stepmodel.RunPassed || r.Origin.HasAssistance() || r.CommitSHA == nil || p.CommitSHA == nil || *r.CommitSHA != *p.CommitSHA {
		return runProblem(publicerr.Conflict)
	}
	if m.ciCounted[r.ID] {
		return nil
	}
	r.Ref, r.Sequence = p.Ref, p.CIAfter
	if m.ciSequences[r.Repo+"\x00"+r.Ref] > r.Sequence {
		return nil
	}
	return m.recordProjection(r, now)
}
func (m *runMemory) recordProjection(r stateport.Run, now time.Time) error {
	key := r.Repo + "\x00" + r.CIProjectionKey()
	m.ciCounted[r.ID] = true
	issue := m.ciIssue(r)
	if r.Status == stepmodel.RunPassed && (issue.ID == 0 || r.ScheduleNotify().IssueOnFailure && issue.State == model.IssueClosed) {
		m.ciSequences[key] = r.Sequence
		return nil
	}
	issue = issue.WithCIOutcome(r.CIOutcome(now))
	if issue.ID == 0 {
		m.issueID++
		issue.ID = m.issueID
	}
	if err := m.saveAuthoredIssue(issue); err != nil {
		return err
	}
	m.ciSequences[key] = r.Sequence
	if r.ScheduleNotify().IssueOnFailure {
		return m.appendEvents([]stateport.EventWrite{r.ScheduleIssueEvent(issue)})
	}
	return nil
}
func (f *Runs) Issue(ctx context.Context, id int64) (model.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "Issue", false); err != nil {
		return model.Issue{}, err
	}
	v, ok := f.data.issues[id]
	if !ok {
		return v, runProblem(publicerr.NotFound)
	}
	return v.Clone(), nil
}
func (f *Runs) Issues(ctx context.Context, scope []string, q model.IssueFilter) ([]model.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "Issues", false); err != nil {
		return nil, err
	}
	if err := q.ValidatePriority(); err != nil {
		return nil, err
	}
	set := []model.Issue{}
	for _, v := range f.data.issues {
		if issueVisible(v, scope) {
			set = append(set, f.data.withIssueWork(ctx, v, stateport.IssueScope{Upstreams: scope, Global: scope == nil}, f.clock()))
		}
	}
	if q.View == "" && q.State == "" {
		q.State = "all"
	}
	return f.data.issuePage(set, q, f.clock()).Issues, nil
}
func issueVisible(v model.Issue, scope []string) bool {
	if scope == nil {
		return true
	}
	for _, repo := range scope {
		if repo == v.Repo || v.Repo == "" && strings.HasPrefix(repo, v.Upstream+"/") {
			return true
		}
	}
	return false
}
func (f *Runs) CreateIssue(ctx context.Context, a stateport.Action, v model.Issue) (model.Issue, error) {
	a.Events = slices.Clone(a.Events)
	if !a.AllowsIssueUpstream(v.Upstream) {
		return model.Issue{}, runProblem(publicerr.Forbidden)
	}
	err := f.movingChange(ctx, "CreateIssue", a.Events, func(m *runMemory) error {
		if !v.Kind.Valid() || v.Title == "" {
			return runProblem(publicerr.InvalidInput)
		}
		var err error
		v, err = v.NormalizeWorkspace()
		if err != nil {
			return err
		}
		if err := m.milestoneAccess(a, v.Milestones); err != nil {
			return err
		}
		v.Author = a.Actor
		m.issueID++
		v.ID = m.issueID
		v.State = model.IssueOpen
		if err := m.checkMilestone(v); err != nil {
			return err
		}
		v.Revision = 1
		v.Occurrences = 1
		v.CreatedAt = f.clock()
		v.UpdatedAt = v.CreatedAt
		a.ObserveIssue(v)
		if err := m.saveAuthoredIssue(v); err != nil {
			return err
		}
		m.record(a.Actor, "issue.create", v.Repo, a.Reason)
		return m.appendEvents(a.IssueAssignment("", v))
	})
	return v, err
}
func (f *Runs) UpdateIssue(ctx context.Context, a stateport.Action, p model.IssuePatch) (model.Issue, error) {
	a.Events = slices.Clone(a.Events)
	if !a.AllowsIssuePatch(p.Upstream) {
		return model.Issue{}, runProblem(publicerr.Forbidden)
	}
	var out model.Issue
	err := p.Validate()
	if err != nil {
		return out, err
	}
	err = f.movingChange(ctx, "UpdateIssue", a.Events, func(m *runMemory) error {
		v, ok := m.issues[p.ID]
		previous := v.Clone()
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		v, err = m.editIssue(ctx, v, p, a)
		out = v.Clone()
		if err != nil {
			return err
		}
		a.ObserveIssueChange(previous, v)
		if err := m.saveAuthoredIssue(v); err != nil {
			return err
		}
		if p.Repo != nil || p.Branch != nil {
			if err := m.closeExplicitlyLinkedIssue(v, a); err != nil {
				return err
			}
			v = m.issues[v.ID]
		}
		out = v.Clone()
		m.record(a.Actor, p.EditAction(), v.Repo, a.Reason)
		return m.appendEvents(a.IssueAssignment(previous.Owner, v))
	})
	return out, err
}
func locked(v model.Issue, owner string, now time.Time) bool {
	return v.Lock != nil && v.Lock.Owner != owner && v.Lock.ExpiresAt.After(now)
}
func (f *Runs) ChangeIssueLock(ctx context.Context, a stateport.Action, q stateport.IssueLockRequest) error {
	a.Events = slices.Clone(a.Events)
	if err := q.Validate(a); err != nil {
		return err
	}
	return f.movingChange(ctx, "ChangeIssueLock", a.Events, func(m *runMemory) error {
		v, ok := m.issues[q.ID]
		previous := v.Clone()
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		observed := m.withIssueWork(ctx, v, stateport.IssueScope{Global: true}, f.clock())
		if err := q.CheckHolder(observed.Lock, f.clock()); err != nil {
			return err
		}
		v = v.Clone()
		if q.Release {
			if v.Lock == nil {
				return noRunChange{}
			}
			v.Release(f.clock())
		} else {
			v.Lock = q.Lock(observed.Lock, f.clock())
			v.LastWorker = nil
			m.renewIssueLease(q.Session(), f.clock(), q.SessionRef)
		}
		a.ObserveIssueChange(previous, v)
		if err := m.saveIssue(v); err != nil {
			return err
		}
		m.record(a.Actor, "issue.lock", v.Repo, a.Reason)
		return nil
	})
}
func (f *Runs) issueState(ctx context.Context, a stateport.Action, q stateport.IssueClose, action string) error {
	a.Events = slices.Clone(a.Events)
	return f.movingChange(ctx, action, a.Events, func(m *runMemory) error {
		v, ok := m.issues[q.ID]
		previous := v.Clone()
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		if v.Revision != q.Revision || v.CIWorkID != q.WorkID {
			return runProblem(publicerr.Conflict)
		}
		if err := m.checkIssueTransition(ctx, v, a, action); err != nil {
			return err
		}
		if action != "CloseIssue" && v.Kind == model.IssueCI {
			return runProblem(publicerr.InvalidTransition)
		}
		if err := m.milestoneTransition(v, action); err != nil {
			return err
		}
		if action == "DeleteIssue" {
			if err := a.CheckIssueDeletion(v); err != nil {
				return err
			}
			a.ObserveIssueChange(previous, v)
			delete(m.issues, v.ID)
		} else if err := m.transitionIssue(v, a, action); err != nil {
			return err
		}
		if action == "CloseIssue" {
			m.recordDetails(a.Actor, action, v.Repo, a.IssueCloseDetails(v))
			return nil
		}
		m.record(a.Actor, action, v.Repo, a.Reason)
		return nil
	})
}
func (f *Runs) CloseIssue(ctx context.Context, a stateport.Action, q stateport.IssueClose) error {
	return f.issueState(ctx, a, q, "CloseIssue")
}
func (f *Runs) ReopenIssue(ctx context.Context, a stateport.Action, q stateport.IssueClose) error {
	return f.issueState(ctx, a, q, "ReopenIssue")
}
func (f *Runs) DeleteIssue(ctx context.Context, a stateport.Action, q stateport.IssueClose) error {
	return f.issueState(ctx, a, q, "DeleteIssue")
}

func (m *runMemory) ciIssue(r stateport.Run) model.Issue {
	var issue model.Issue
	for _, v := range m.issues {
		if v.Kind == model.IssueCI && v.Repo == r.Repo && v.Branch == r.Ref && v.CIOrigin == r.CIOrigin() {
			issue = v.Clone()
			break
		}
	}
	return issue
}

// issueInSet matches the filter's repository, kind and query, the selectors
// that also bound the list's counts.
func (m *runMemory) issueInSet(v model.Issue, q model.IssueFilter) bool {
	lock := v.Lock
	if lock == nil {
		lock = v.LastWorker
	}
	return (!q.AwaitingVerification || v.AwaitingVerification != nil) && q.MatchesOwner(v.Owner) && m.inWorkspace(v, q) && q.MatchesLabels(v.Labels) && q.MatchesAgent(lock, v.RunAgent, q.LiveAgents[v.ID]...) &&
		(q.Repo == "" || q.Repo == v.Repo) && q.IncludesKind(v.Kind) &&
		model.ListWordsMatch(q.Query, fmt.Sprintf("#%d", v.ID), v.Title, v.ShortTitle, v.Body, v.Repo, strings.Join(v.Labels, " "))
}

func issueSelected(v model.Issue, q model.IssueFilter) bool {
	return q.MatchesView(v.View) && q.MatchesState(string(v.State))
}

func patchIssue(v model.Issue, p model.IssuePatch) model.Issue {
	if p.Title != nil {
		v.Title = *p.Title
	}
	if p.Body != nil {
		v.Body = *p.Body
	}
	if p.Upstream != nil {
		v.Upstream = *p.Upstream
	}
	return v
}

func (m *runMemory) saveAuthoredIssue(v model.Issue) error {
	if err := model.CheckIssueBudget(v); err != nil {
		return err
	}
	return m.saveIssue(v)
}

// saveIssue is the single issue write point on the transaction's private snapshot.
func (m *runMemory) saveIssue(v model.Issue) error {
	m.issues[v.ID] = v.Clone()
	return nil
}

func (m *runMemory) checkIssueTransition(ctx context.Context, v model.Issue, a stateport.Action, action string) error {
	if action == "CloseIssue" {
		if err := a.CheckIssueClose(v); err != nil {
			return err
		}
	}
	if (action == "CloseIssue" || action == "DeleteIssue") && v.State != model.IssueClosed {
		observed := m.withIssueWork(ctx, v, stateport.IssueScope{Global: true}, m.now)
		if err := a.CheckWorkHolder(observed.Lock, m.now); err != nil {
			return err
		}
	} else if action != "CloseIssue" && v.State != model.IssueClosed && locked(v, a.Actor, m.now) {
		return runProblem(publicerr.Conflict)
	}
	return nil
}
func (m *runMemory) transitionIssue(v model.Issue, a stateport.Action, action string) error {
	previous := v.Clone()
	v = v.Clone()
	if (action == "CloseIssue" || v.State == model.IssueClosed) && v.Release(m.now) {
		if err := m.appendEvents(a.LeaseEvent(v, model.EventIssueReleased)); err != nil {
			return err
		}
	}
	v.AwaitingVerification = nil
	v.State = model.IssueClosed
	v.ClosedAt = new(m.now)
	v.ClosedBy = a.Actor
	if action == "ReopenIssue" {
		v.State = model.IssueOpen
		v.ClosedAt = nil
		v.ClosedBy = ""
		v.ReopenedAt = new(m.now)
		v.ReleasedIn = ""
	}
	v.Revision++
	v.UpdatedAt = m.now
	a.ObserveIssueChange(previous, v)
	if err := m.saveIssue(v); err != nil {
		return err
	}
	return nil
}
