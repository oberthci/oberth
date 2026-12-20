package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
)

const issueBytes = model.IssueBytes

// Evidence is bounded separately so an accepted complete body stays readable.
const issueReadBytes = issueBytes + (64 << 10)

func (s *Service) issue(ctx context.Context, a actor.Actor, id int64) (model.Issue, error) {
	v, err := s.c.People.Issues.ScopedIssue(ctx, issueReadScope(a), id)
	if isMissing(err) {
		if a.PushOnly() {
			return model.Issue{}, (stateport.Action{Actor: a.Identity, Caller: a}).CheckIssueClaim(model.Issue{ID: id}, s.c.Now())
		}
		return model.Issue{}, refuse(issueMissing)
	}
	if err == nil {
		err = (stateport.Action{Actor: a.Identity, Caller: a}).CheckIssueClaim(v, s.c.Now())
	}
	if err != nil {
		return model.Issue{}, err
	}
	v = publicIssueLease(v, a)
	v.Next = model.ClaimNext(v, a.Identity, s.c.Now())
	return v, err
}
func issueReadScope(a actor.Actor) stateport.IssueScope {
	scope := a.RepositoryGrant()
	return stateport.IssueScope{Upstreams: scope, Global: a.Admin && scope == nil}
}

func issueWindow(raw string, fallback time.Duration, field string) (time.Duration, error) {
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, bad(field)
	}
	return d, nil
}

// withoutExpiredLock observes an expired lock as absent; it never writes.
func withoutExpiredLock(v model.Issue, now time.Time) model.Issue {
	if v.Lock != nil && !v.Lock.Live(now) {
		v.LastWorker = v.Lock
		v.Lock = nil
	}
	return v
}
func (s *Service) PrepareIssueGet(ctx context.Context, c apicontract.Caller, q apicontract.IssueGetArgs) (apicontract.Call[model.Issue], error) {
	a, err := s.peopleAllow(ctx, c.Actor, "issue_get")
	if err != nil {
		return nil, err
	}
	window := q.Activity
	if window == "all" {
		window = "24h"
	}
	activity, err := issueWindow(window, 6*time.Hour, "activity")
	if err != nil || activity > 24*time.Hour {
		return nil, bad("activity")
	}
	if _, err = s.issue(ctx, a, q.ID); err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (model.Issue, error) {
		return authorizedRead(ctx, s, readAuthority{a, "issue_get"}, func(ctx context.Context, a actor.Actor) (model.Issue, error) {
			v, e := s.issue(ctx, a, q.ID)
			if e != nil {
				return v, e
			}
			now := s.c.Now()
			rows := []model.Issue{withoutExpiredLock(v, now)}
			s.observeDelivery(ctx, a, rows)
			v = rows[0]
			v.View = v.WorkspaceView(now)
			if q.Activity == "all" {
				s.observeIssueMilestone(ctx, a, &v)
			}
			if q.Activity != "" {
				_ = s.issueActivity(ctx, a, &v, stateport.IssueActivityQuery{All: q.Activity == "all", Since: now.Add(-activity), Until: now})
			}
			return s.issueDetailResult(ctx, apicontract.Caller{Actor: a, HTTPRead: c.HTTPRead}, v, now)
		})
	}), nil
}

func (s *Service) PrepareIssueList(ctx context.Context, c apicontract.Caller, q apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
	a, e := s.peopleAllow(ctx, c.Actor, "issue_list")
	if e != nil {
		return nil, e
	}
	// Omitted upstreams select all; a list, even an empty one, only narrows.
	selected := slices.Clone(q.Upstreams)
	slices.Sort(selected)
	selected = slices.Compact(selected)
	if slices.ContainsFunc(selected, func(name string) bool { return reponame.ValidateUpstreamName(name) != nil }) {
		return nil, bad("upstreams")
	}
	if q.Repo != "" {
		r, err := s.resolveRepo(ctx, a, q.Repo)
		if err != nil {
			return nil, err
		}
		q.Repo = r.Canonical
	}
	f := model.IssueFilter{Priority: q.Priority, View: q.View, Milestones: slices.Clone(q.Milestones), Milestone: q.Milestone, Label: q.Label, Labels: slices.Clone(q.Labels), Agent: q.Agent, Repo: q.Repo, Kind: model.IssueKind(q.Kind), State: q.State, Query: q.Query, Before: q.Before, After: q.After, Limit: q.Limit}
	f.MilestoneState = q.MilestoneState
	f.MilestoneQuery, f.MilestoneLimit, f.MilestoneBefore, f.MilestoneAfter = q.MilestoneQuery, q.MilestoneLimit, q.MilestoneBefore, q.MilestoneAfter
	f.Unassigned = q.Unassigned
	f.Workspace, f.WorkspaceMilestone = q.Workspace, q.WorkspaceMilestone
	if f.Limit == 0 {
		f.Limit = 50
	}
	if err := issueSelectors(f); err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.IssuePage, error) {
		return authorizedRead(ctx, s, readAuthority{a, "issue_list"}, func(ctx context.Context, a actor.Actor) (apicontract.IssuePage, error) {
			scope := selectedIssueScope(a, selected)
			reader := c
			reader.Actor = a
			page, err := s.issuePage(ctx, scope, f, reader)
			return page, err
		})
	}), nil
}

func selectedIssueScope(a actor.Actor, selected []string) stateport.IssueScope {
	scope := issueReadScope(a)
	if selected != nil {
		if scope.Upstreams == nil {
			scope.Upstreams = selected
		} else {
			scope.Upstreams = slices.DeleteFunc(slices.Clone(scope.Upstreams), func(name string) bool {
				upstream, _, _ := strings.Cut(name, "/")
				return !slices.Contains(selected, upstream)
			})
		}
	}
	return scope
}

// issuePage returns metadata rows with their totals; each cursor is offered
// only when issues lie beyond the page in its direction.
func (s *Service) issuePage(ctx context.Context, scope stateport.IssueScope, f model.IssueFilter, c apicontract.Caller) (apicontract.IssuePage, error) {
	page, err := s.c.People.Issues.ScopedIssues(ctx, scope, f)
	out := apicontract.IssuePage{Issues: []model.Issue{}, Counts: page.Counts, Suggestions: page.Suggestions,
		Total: page.Total, Offset: page.Offset, Workspace: page.Workspace}
	if err != nil {
		return out, err
	}
	fillMilestoneList(&out, page)
	now := s.c.Now()
	includeRows := f.Workspace && c.PassiveRead
	agents := page.LeaseAgents
	if roster := apicontract.ReadAgentRoster(ctx); roster != nil {
		includeRows = f.Workspace && c.HTTPRead
		agents, err = roster(ctx, apicontract.AgentRosterQuery{Scope: scope, Now: now, Claims: page.AgentClaims})
		if err != nil {
			return out, err
		}
	} else if presence := apicontract.Presence(ctx); presence != nil && includeRows {
		presence.ObserveAgents(c.Actor, now, agents)
	}
	online := model.OnlineAgents(agents, includeRows)
	out.Agents = &online
	for _, v := range page.Issues {
		v.Body = ""
		v.History = nil
		v = withoutExpiredLock(publicIssueLease(v, c.Actor), now)
		v.Next = model.ClaimNext(v, c.Actor.Identity, now)
		out.Issues = append(out.Issues, v)
	}
	if n := len(out.Issues); n > 0 {
		if page.Offset > 0 {
			out.NextAfter = out.Issues[0].ID
		}
		if page.Offset+n < page.Total {
			out.NextBefore = out.Issues[n-1].ID
		}
	}
	return out, nil
}

func fillMilestoneList(out *apicontract.IssuePage, page stateport.IssuePage) {
	workspace := page.Workspace
	if workspace == nil {
		return
	}
	rows := make([]apicontract.IssueMilestoneRow, 0, len(workspace.Milestones))
	for _, m := range workspace.Milestones {
		row := apicontract.IssueMilestoneRow{ID: m.ID, Title: m.Title, ShortTitle: m.ShortTitle, State: m.State, Due: m.Due,
			IssueMilestoneCount: page.MilestoneCounts[m.ID]}
		if len(m.Milestones) != 0 {
			row.Parent = new(m.Milestones[0])
		}
		rows = append(rows, row)
	}
	out.Milestones = &rows
	out.MilestonesOffset, out.MilestonesTotal = &workspace.Offset, &workspace.Total
	out.MilestoneNextBefore, out.MilestoneNextAfter = workspace.Before, workspace.After
	out.UnassignedCount = new(page.MilestoneCounts[0].Count)
}

func (s *Service) PrepareIssueCreate(ctx context.Context, c apicontract.Caller, q apicontract.IssueCreateArgs) (apicontract.Call[apicontract.IssueResult], error) {
	a, e := s.peopleAllow(ctx, c.Actor, "issue_create")
	if e != nil {
		return nil, e
	}
	if e = issueCreateScope(a, q); e != nil {
		return nil, e
	}
	if q.Body == nil || strings.TrimSpace(q.Title) == "" {
		return nil, bad("title/body")
	}
	if len(*q.Body)+len(q.Title) > issueBytes {
		return nil, refuse(issueTooLarge)
	}
	issue, err := s.newWorkspaceIssue(ctx, a, q)
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.IssueResult, error) {
		upstream, err := s.workspaceUpstream(ctx, a, issue)
		if err != nil {
			return apicontract.IssueResult{}, err
		}
		issue.Upstream = upstream
		v, err := s.c.People.Issues.CreateIssue(ctx, s.peopleAction(a, "issue.created", q.Reason, ""), issue)
		return issueResult(v, a, s.c.Now()), err
	}), nil
}
func issueScope(a actor.Actor, upstream string) error {
	if reponame.ValidateUpstreamName(upstream) != nil {
		return bad("upstream")
	}
	if len(a.Scope) > 0 && !slices.Contains(a.Scope, upstream) {
		return refuse(missing)
	}
	return nil
}
func issueResult(v model.Issue, a actor.Actor, now time.Time) apicontract.IssueResult {
	v = publicIssueLease(v, a)
	v.Next = model.ClaimNext(v, a.Identity, now)
	return apicontract.IssueResult{ID: v.ID, State: v.State, UpdatedAt: &v.UpdatedAt, Occurrences: v.Occurrences, Issue: &v}
}
func (s *Service) PrepareIssueUpdate(ctx context.Context, c apicontract.Caller, q apicontract.IssueUpdateArgs) (apicontract.Call[apicontract.IssueResult], error) {
	q.Agent, q.Host = agentIssueLabel(c, q.Agent, q.Host)
	a, e := s.peopleAllow(ctx, c.Actor, "issue_update")
	e = errors.Join(e, issueSessionError(q.Agent, q.Host), issueLockDisplayError(model.IssueLockDisplay{Vendor: q.Vendor}))
	if e != nil {
		return nil, e
	}
	issue, e := s.issue(ctx, a, q.ID)
	if e != nil {
		return nil, e
	}
	if q.Upstream != nil {
		if !a.Admin || len(a.Scope) > 0 {
			return nil, refuse(installation)
		}
		if e = workspaceScope(a, issue.Kind, *q.Upstream); e != nil {
			return nil, e
		}
	}
	q, e = s.issueCodePatch(ctx, a, issue, q)
	if e != nil {
		return nil, e
	}
	p := model.IssuePatch{Priority: issuePriority(q.Priority), Repo: q.Repo, Branch: q.Branch, Labels: q.Labels, Milestones: q.Milestones, AddMilestones: q.AddMilestones, RemoveMilestones: q.RemoveMilestones, Due: q.Due, ID: q.ID, ExpectedRevision: q.ExpectedRevision, Title: q.Title, ShortTitle: q.ShortTitle, Body: q.Body, Upstream: q.Upstream}
	p = p.Clone()
	return bounded(func(ctx context.Context) (apicontract.IssueResult, error) {
		if p.Upstream != nil && *p.Upstream != "global" {
			if _, err := s.requireUpstreams(ctx, []string{*p.Upstream}); err != nil {
				return apicontract.IssueResult{}, err
			}
		}
		fact := s.issueSessionAction(a, model.IssueSession{Agent: q.Agent, Host: q.Host}, q.Reason, "")
		fact.LeaseSession = c.LeaseSession
		fact.IssueVendor = q.Vendor
		fact.IssueHead = s.issueLinkHead(ctx, issue, p)
		v, err := s.c.People.Issues.UpdateIssue(ctx, fact, p)
		return issueResult(v, a, s.c.Now()), err
	}), nil
}
func (s *Service) PrepareIssueAppend(ctx context.Context, c apicontract.Caller, q apicontract.IssueAppendArgs) (apicontract.Call[apicontract.IssueResult], error) {
	q.Agent, q.Host = agentIssueLabel(c, q.Agent, q.Host)
	a, e := s.peopleAllow(ctx, c.Actor, "issue_append")
	e = errors.Join(e, issueSessionError(q.Agent, q.Host))
	if e != nil {
		return nil, e
	}
	return bounded(func(ctx context.Context) (apicontract.IssueResult, error) {
		a, err := s.peopleAllow(ctx, a, "issue_append")
		if err != nil {
			return apicontract.IssueResult{}, err
		}
		v, err := s.issue(ctx, a, q.ID)
		if err != nil {
			return apicontract.IssueResult{}, err
		}
		session := model.IssueSession{Owner: a.Identity, Agent: q.Agent, Host: q.Host}
		header := issueNoteHeader(session)
		if session.Host == "" && v.Lock != nil && v.Lock.Host != "" {
			session.Host = c.Host
		}
		body := v.Body + "\n\n" + header + "\n" + q.Text
		fact := s.issueSessionAction(a, session, q.Reason, v.Repo)
		fact.LeaseSession = c.LeaseSession
		fact.Events[0].Event.Data, _ = json.Marshal([]model.IssueActivity{{Time: fact.Events[0].Event.At, Kind: "note", Summary: model.IssueActivityText(q.Text), Actor: a.Identity}})
		v, err = s.c.People.Issues.UpdateIssue(ctx, fact, model.IssuePatch{ID: q.ID, ExpectedRevision: &v.Revision, Body: &body})
		out := issueResult(v, a, s.c.Now())
		out.AppendedBytes = len(q.Text)
		return out, err
	}), nil
}

func issueNoteHeader(session model.IssueSession) string {
	label := session.AgentLabel()
	if session.Agent != "" {
		label += " · unverified"
	}
	return "[" + label + "]"
}

type issueAction struct {
	ID             int64
	Action, Reason string
	Session        model.IssueSession
}

// ciIssueClose admits the one change a person makes to a CI issue: an
// unscoped administrator closes it, which clears an issue no later run will
// close, and says why, since it overrides run evidence. Runs own every other
// change; a scoped administrator is refused like any uplink.
func ciIssueClose(a actor.Actor, q issueAction) error {
	if q.Action != "issue_close" || !a.Admin || len(a.Scope) > 0 {
		return refuse(ciIssueManaged)
	}
	if strings.TrimSpace(q.Reason) == "" {
		return bad("reason")
	}
	return nil
}

func (s *Service) issueTransition(ctx context.Context, c apicontract.Caller, q issueAction) (apicontract.Call[apicontract.IssueResult], error) {
	q.Session.Agent, q.Session.Host = agentIssueLabel(c, q.Session.Agent, q.Session.Host)
	a, e := s.peopleAllow(ctx, c.Actor, q.Action)
	e = errors.Join(e, issueSessionError(q.Session.Agent, q.Session.Host))
	if e != nil {
		return nil, e
	}
	if _, e = s.issue(ctx, a, q.ID); e != nil {
		return nil, e
	}
	return bounded(func(ctx context.Context) (apicontract.IssueResult, error) {
		v, err := s.issue(ctx, a, q.ID)
		if err != nil {
			return apicontract.IssueResult{}, err
		}
		if v.Kind == model.IssueCI {
			if err := ciIssueClose(a, q); err != nil {
				return apicontract.IssueResult{}, err
			}
		}
		request := stateport.IssueClose{ID: q.ID, Revision: v.Revision, WorkID: v.CIWorkID}
		fact := s.issueSessionAction(a, q.Session, q.Reason, v.Repo)
		switch q.Action {
		case "issue_close":
			err = s.c.People.Issues.CloseIssue(ctx, fact, request)
		case "issue_reopen":
			err = s.c.People.Issues.ReopenIssue(ctx, fact, request)
		case "issue_delete":
			err = s.c.People.Issues.DeleteIssue(ctx, fact, request)
		}
		if err != nil {
			return apicontract.IssueResult{}, err
		}
		if q.Action == "issue_delete" {
			return apicontract.IssueResult{ID: q.ID, Deleted: true}, nil
		}
		v, err = s.issue(ctx, a, q.ID)
		return issueResult(v, a, s.c.Now()), err
	}), nil
}
func (s *Service) PrepareIssueClose(ctx context.Context, c apicontract.Caller, q apicontract.IssueCloseArgs) (apicontract.Call[apicontract.IssueResult], error) {
	return s.issueTransition(ctx, c, issueAction{ID: q.ID, Action: "issue_close", Reason: q.Reason, Session: model.IssueSession{Agent: q.Agent, Host: q.Host}})
}
func (s *Service) PrepareIssueReopen(ctx context.Context, c apicontract.Caller, q apicontract.IssueReopenArgs) (apicontract.Call[apicontract.IssueResult], error) {
	return s.issueTransition(ctx, c, issueAction{ID: q.ID, Action: "issue_reopen", Reason: q.Reason})
}
func (s *Service) PrepareIssueDelete(ctx context.Context, c apicontract.Caller, q apicontract.IssueDeleteArgs) (apicontract.Call[apicontract.IssueResult], error) {
	return s.issueTransition(ctx, c, issueAction{ID: q.ID, Action: "issue_delete", Reason: q.Reason, Session: model.IssueSession{Agent: q.Agent, Host: q.Host}})
}
func (s *Service) PrepareIssueLock(ctx context.Context, c apicontract.Caller, q apicontract.IssueLockArgs) (apicontract.Call[model.IssueLock], error) {
	q.Agent, q.Host = agentIssueLabel(c, q.Agent, q.Host)
	a, e := s.peopleAllow(ctx, c.Actor, "issue_lock")
	e = errors.Join(e, issueSessionError(q.Agent, q.Host))
	if e != nil {
		return nil, e
	}
	if _, e = s.issue(ctx, a, q.ID); e != nil {
		return nil, e
	}
	q, e = s.issueLeaseMappings(ctx, a, q)
	if e != nil {
		return nil, e
	}
	vendor := q.Vendor
	if vendor == "" {
		vendor = c.AgentVendor
	}
	display := model.IssueLockDisplay{Vendor: vendor, Host: q.Host, Account: q.Account}
	if e = issueLockDisplayError(display); e != nil {
		return nil, e
	}
	return bounded(func(ctx context.Context) (model.IssueLock, error) {
		kind := string(model.EventIssueLeased)
		if q.Release {
			kind = string(model.EventIssueReleased)
		}
		err := s.c.People.Issues.ChangeIssueLock(ctx, s.peopleAction(a, kind, q.Reason, ""), stateport.IssueLockRequest{ID: q.ID, Owner: a.Identity, Agent: q.Agent, Takeover: q.Takeover, Release: q.Release, SessionRef: c.LeaseSession, Repos: q.Repos, Branches: q.Branches, Display: display})
		if err != nil {
			return model.IssueLock{}, err
		}
		v, err := s.issue(ctx, a, q.ID)
		if err != nil {
			return model.IssueLock{}, err
		}
		if q.Release {
			return model.IssueLock{}, nil
		}
		if v.Lock == nil {
			return model.IssueLock{}, refuse(unavailable)
		}
		return *v.Lock, nil
	}), nil
}

func issueSelectors(f model.IssueFilter) error {
	var errs []error
	errs = append(errs, issuePagingSelectors(f), issueViewSelector(f), f.ValidatePriority())
	if f.WorkspaceMilestone < 0 || f.WorkspaceMilestone > 0 && !f.Workspace {
		errs = append(errs, bad("workspace_milestone"))
	}
	if !f.ValidMilestones() {
		errs = append(errs, bad("milestone"))
	}
	if f.Label != "" {
		_, err := model.NormalizeIssueLabel(f.Label)
		errs = append(errs, err)
	}
	if f.Kind != "" && !f.Kind.Valid() {
		errs = append(errs, bad("kind"))
	}
	if f.State != "" && f.State != "all" && !model.IssueState(f.State).Valid() {
		errs = append(errs, bad("state"))
	}
	return errors.Join(errs...)
}

func issuePagingSelectors(f model.IssueFilter) error {
	if !f.ValidMilestonePaging() {
		return bad("milestone paging")
	}
	if f.Limit < 1 || f.Limit > 50 || f.Before < 0 || f.After < 0 {
		return bad("limit or cursor")
	}
	if f.Before > 0 && f.After > 0 {
		return bad("after")
	}
	return nil
}

func issueViewSelector(f model.IssueFilter) error {
	if !model.ValidIssueView(f.View) {
		return bad("view")
	}
	return nil
}

func issueLockDisplayError(display model.IssueLockDisplay) error {
	if !display.Valid() {
		return bad("lock display identity")
	}
	return nil
}
