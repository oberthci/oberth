package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"strings"
	"time"
)

func (m *runMemory) withIssueWork(ctx context.Context, v model.Issue, scope stateport.IssueScope, now time.Time) model.Issue {
	v = v.Clone()
	v.RunAgent, v.RunLive = m.issueRunActor(v, scope)
	m.readClosedBy(&v)
	if v.Lock == nil {
		return v
	}
	observeIssueSession(ctx, v)
	m.observeMergedClaim(v)
	m.observeLeaseRuns(ctx, v, scope)
	return finishIssueWork(v, now)
}

func (m *runMemory) observeLeaseRuns(ctx context.Context, v model.Issue, scope stateport.IssueScope) {
	var covering *model.IssueLeaseRun
	for _, member := range m.issues {
		if member.Lock == nil || member.Lock.Session() != v.Lock.Session() {
			continue
		}
		member = member.Clone()
		observeIssueSession(ctx, member)
		m.observeMergedClaim(member)
		covering = m.observeMemberRuns(v, member, scope, covering)
	}
	if covering != nil {
		v.Lock.RunID, v.Lock.RunState = covering.ID, covering.State
	}
}

func (m *runMemory) observeMergedClaim(v model.Issue) {
	ids, _ := model.FixBranchIssues(v.Branch)
	if v.State != model.IssueOpen || v.Kind != model.IssueManual || !slices.Contains(ids, v.ID) {
		return
	}
	branch := stateport.IssueBranch{Repo: v.Repo, Ref: v.Branch, IssueID: v.ID}
	var first time.Time
	found := false
	for _, p := range m.promotions {
		if at, ok := m.issuePromotionLanding(branch, v.ID, p); ok {
			found = true
			if first.IsZero() || !at.IsZero() && at.Before(first) {
				first = at
			}
		}
	}
	if found {
		v.Lock.ObserveMerge(first)
	}
}

func (m *runMemory) observeMemberRuns(v, member model.Issue, scope stateport.IssueScope, covering *model.IssueLeaseRun) *model.IssueLeaseRun {
	for _, run := range m.runs {
		r := issueLeaseEvidence(run)
		if !r.Keeps(member) {
			continue
		}
		if member.ID == v.ID {
			v.Lock.RunLive = true
		}
		code := model.Issue{Repo: r.Repo, Upstream: strings.SplitN(r.Repo, "/", 2)[0]}
		if !issueInScope(code, scope) {
			continue
		}
		if r.NewerThan(v.Lock.AgentRun) {
			v.Lock.AgentRun = &r
		}
		if member.ID == v.ID && r.NewerThan(covering) {
			covering = &r
		}
	}
	return covering
}
func finishIssueWork(v model.Issue, now time.Time) model.Issue {
	if v.Lock.EndedAt != nil {
		v.Lock.AgentRun = nil
		v.Lock.RunLive = false
		v.Lock.RunID = ""
		v.Lock.RunState = ""
	}
	v.Lock.SecondsLeft = v.Lock.Remaining(now)
	return v
}
func (m *runMemory) renewIssueLease(session model.IssueSession, now time.Time, ref string) {
	for id, v := range m.issues {
		if v.Lock != nil && v.Lock.EndedAt == nil && now.Before(v.Lock.ExpiresAt) && v.Lock.HeldBy(session) && v.Lock.SessionRef == ref {
			v = v.Clone()
			v.Lock.ExpiresAt = now.Add(model.IssueLeaseDuration)
			m.issues[id] = v
		}
	}
}

func observeIssueSession(ctx context.Context, v model.Issue) {
	stateport.ObserveIssueSession(ctx, v.Lock)
	if v.State == model.IssueClosed {
		end := v.Lock.AcquiredAt
		v.Lock.EndedAt = &end
	}
}
func issueLeaseEvidence(run stateport.Run) model.IssueLeaseRun {
	r := model.IssueLeaseRun{ID: run.ID, Repo: run.Repo, Ref: run.Ref, Actor: run.Origin.Actor, Trigger: string(run.Origin.Trigger), CreatedAt: run.CreatedAt, Sequence: run.Sequence, State: stateport.IssueLeaseRunState(run.Status, run.Steps, run.DisplayReason)}
	r.Step, r.ActivityAt = stateport.IssueLeaseRunActivity(run.Steps, r.CreatedAt, r.State)
	return r
}

func (m *runMemory) issueRunActor(v model.Issue, scope stateport.IssueScope) (string, bool) {
	code := model.Issue{Repo: v.Repo, Upstream: strings.SplitN(v.Repo, "/", 2)[0]}
	var latest stateport.Run
	if v.State == model.IssueOpen && issueInScope(code, scope) {
		for _, run := range m.runs {
			r := issueLeaseEvidence(run)
			if run.Sequence <= latest.Sequence || r.Repo != v.Repo || !slices.Contains([]string{"queued", "running", "held", "lock_wait"}, r.State) {
				continue
			}
			ids, _ := model.FixBranchIssues(r.Ref)
			if v.Branch != "" && r.Ref == model.IssueCodeRef(v.Branch) || slices.Contains(ids, v.ID) {
				latest = run
			}
		}
	}

	return latest.Origin.Actor, latest.Sequence != 0
}

func (m *runMemory) readClosedBy(v *model.Issue) {
	if v.State != model.IssueClosed || v.ClosedAt == nil || v.ClosedBy != "" {
		return
	}
	if v.Closer != "" {
		v.ClosedBy = v.Closer
		return
	}
	if v.Kind == model.IssueCI {
		v.ClosedBy = "system"
		return
	}
	v.ClosedBy = m.releaseCloser(v)
}

func (m *runMemory) releaseCloser(v *model.Issue) string {
	for i := len(m.events) - 1; i >= 0; i-- {
		e := m.events[i]
		if e.Kind == string(model.EventIssueUpdated) && e.IssueID == v.ID && e.Repo == v.Repo &&
			e.Upstream == v.Upstream && e.At.Equal(*v.ClosedAt) && e.Summary == "Released; issue closed" {
			for _, row := range stateport.IssueEventActivity(e) {
				if row.Kind == "delivery" {
					return row.Actor
				}
			}
		}
	}
	return ""
}
