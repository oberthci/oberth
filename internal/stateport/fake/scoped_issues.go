package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"sort"
	"strings"
	"time"
)

func issueInScope(v model.Issue, scope stateport.IssueScope) bool {
	return scope.IncludesIssue(v.Upstream, v.Repo)
}
func (f *Runs) ScopedIssue(ctx context.Context, scope stateport.IssueScope, id int64) (model.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "ScopedIssue", false); err != nil {
		return model.Issue{}, err
	}
	v, ok := f.data.issues[id]
	if !ok || !issueInScope(v, scope) {
		return model.Issue{}, runProblem(publicerr.NotFound)
	}
	v = f.data.withIssueWork(ctx, v, scope, f.clock())
	return v, nil
}

func (f *Runs) IssueDelivery(ctx context.Context, scope stateport.IssueScope, ids []int64) (map[int64]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "IssueDelivery", false); err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, id := range ids {
		if v, ok := f.data.issues[id]; ok && issueInScope(v, scope) {
			if d := f.data.withIssueDelivery(v, scope).Delivery; d != "" {
				out[id] = d
			}
		}
	}
	return out, nil
}
func (f *Runs) ScopedIssues(ctx context.Context, scope stateport.IssueScope, q model.IssueFilter) (stateport.IssuePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "ScopedIssues", false); err != nil {
		return stateport.IssuePage{}, err
	}
	if !validIssueListSelectors(q) {
		return stateport.IssuePage{}, runProblem(publicerr.InvalidInput)
	}
	set := []model.Issue{}
	candidates := q
	if q.Workspace {
		candidates.Priority = ""
	}
	for _, v := range f.data.issues {
		if issueInScope(v, scope) && f.data.issueInSet(v, candidates) {
			v = v.Clone()
			v = f.data.withIssueDelivery(v, scope)
			v = f.data.withIssueWork(ctx, v, scope, f.clock())
			set = append(set, v)
		}
	}
	page := filteredIssuePage(set, q, f.clock())
	page.LeaseAgents, page.AgentClaims = f.data.leaseAgents(ctx, scope, f.clock())
	if q.Workspace {
		page.Workspace = f.data.issueWorkspace(ctx, scope, q, f.clock())
	}
	return page, nil
}

func validIssueListSelectors(q model.IssueFilter) bool {
	return q.ValidatePriority() == nil && model.ValidIssueView(q.View) && q.ValidMilestonePaging() && q.ValidMilestones() && q.Limit >= 1 && q.Before >= 0 && q.After >= 0 && (q.Before == 0 || q.After == 0)
}

// Workspace priority counts compare candidates; row totals retain priority.
func filteredIssuePage(set []model.Issue, q model.IssueFilter, now time.Time) stateport.IssuePage {
	if !q.Workspace {
		return issuePage(set, q, now)
	}
	var priorities model.IssueCounts
	selected := []model.Issue{}
	for _, v := range set {
		if q.IncludesPriority(v.Priority) {
			selected = append(selected, v)
		}
		v.View = v.WorkspaceView(now)
		if issueSelected(v, q) {
			priorities.CountPriority("", v.Priority, 1)
		}
	}
	page := issuePage(selected, q, now)
	page.Counts.High, page.Counts.Medium, page.Counts.Low = priorities.High, priorities.Medium, priorities.Low
	return page
}

// issuePage pages an issue set as the store does: newest first, one cursor,
// and totals over the same set observed at now.
func issuePage(set []model.Issue, q model.IssueFilter, now time.Time) stateport.IssuePage {
	sort.Slice(set, func(i, j int) bool { return set[i].ID > set[j].ID })
	page := stateport.IssuePage{Issues: []model.Issue{}, Finished: &model.IssueFinished{}}
	selected := []model.Issue{}
	for _, v := range set {
		v.View = v.WorkspaceView(now)
		countIssue(&page.Counts, v, now)
		if v.State == model.IssueOpen && (v.Delivery == "merged" || v.Delivery == "released") {
			page.Finished.Count++
			if page.Finished.OldestAt == nil || v.UpdatedAt.Before(*page.Finished.OldestAt) {
				page.Finished.OldestAt = new(v.UpdatedAt)
			}
		}
		if issueSelected(v, q) {
			selected = append(selected, v)
		}
	}
	page.Total = len(selected)
	page.Issues = append(page.Issues, issueWindow(selected, q)...)
	newer := q.After
	switch {
	case len(page.Issues) > 0:
		newer = page.Issues[0].ID
	case q.Before > 0:
		newer = q.Before - 1
	}
	for _, v := range selected {
		if v.ID > newer {
			page.Offset++
		}
	}
	return page
}

// issueWindow is the page of a newest-first selection at the filter's cursor.
func issueWindow(selected []model.Issue, q model.IssueFilter) []model.Issue {
	start, end := 0, len(selected)
	for i, v := range selected {
		if q.After > 0 && v.ID <= q.After {
			end = i
			break
		}
		if q.Before > 0 && v.ID >= q.Before {
			start = i + 1
		}
	}
	if q.After > 0 {
		return selected[max(start, end-q.Limit):end]
	}
	return selected[start:min(end, start+q.Limit)]
}

func issueWorking(v model.Issue) bool {
	return v.View == "working"
}

func countIssue(c *model.IssueCounts, v model.Issue, now time.Time) {
	c.CountIssue(v.View, v.Delivery, 1)
	c.CountPriority(v.View, v.Priority, 1)
	if issueWorking(v) && v.Lock != nil && v.Lock.Live(now) {
		c.AddAgent(v.Lock.Session().AgentKey())
	}
}

func issueStatus(v model.Issue) model.IssueWorkStatus {
	return model.IssueWorkStatus(v.View)
}

func (m *runMemory) issueWorkspace(ctx context.Context, scope stateport.IssueScope, q model.IssueFilter, now time.Time) *model.IssueWorkspace {
	out := &model.IssueWorkspace{Milestones: []model.MilestoneProgress{}}
	out.Milestones = m.workspaceMilestones(scope, q.WorkspaceMilestone)
	for _, v := range m.issues {
		if !m.workspaceIssue(v, scope, q) {
			continue
		}
		v = m.withIssueWork(ctx, m.withIssueDelivery(v, scope), scope, now)
		if q.Working && v.WorkspaceView(now) != "working" {
			continue
		}
		v.View = v.WorkspaceView(now)
		countIssue(&out.Counts, v, now)
		if len(v.Milestones) == 0 {
			countIssue(&out.Unassigned, v, now)
		}
		m.countMilestoneProgress(out, v, now)
	}
	out.PageMilestones(q)
	return out
}

func (m *runMemory) countMilestoneProgress(out *model.IssueWorkspace, v model.Issue, now time.Time) {
	for i := range out.Milestones {
		row := &out.Milestones[i]
		if row.Counts != nil && m.inMilestone(v, row.ID) {
			countIssue(row.Counts, v, now)
			if v.State == model.IssueClosed {
				row.ObserveClosedAt(v.ClosedAt)
			}
		}
	}
}

func (m *runMemory) workspaceIssue(v model.Issue, scope stateport.IssueScope, q model.IssueFilter) bool {
	return issueInScope(v, scope) && m.issueInSet(v, q.ForMilestoneCounts()) && (q.WorkspaceMilestone == 0 || m.inMilestone(v, q.WorkspaceMilestone))
}

func (m *runMemory) withIssueDelivery(v model.Issue, scope stateport.IssueScope) model.Issue {
	code := v
	code.Upstream = strings.SplitN(v.Repo, "/", 2)[0]
	if v.Kind == model.IssueManual && v.Repo != "" && issueInScope(code, scope) {
		if v.State == model.IssueClosed && v.ReleasedIn != "" {
			v.Delivery = "released"
		} else {
			v.Delivery = m.issueDelivery(stateport.IssueBranch{Repo: v.Repo, Ref: v.Branch, IssueID: v.ID})
		}
	}
	return v
}
func (m *runMemory) workspaceMilestones(scope stateport.IssueScope, id int64) []model.MilestoneProgress {
	out := &model.IssueWorkspace{Milestones: []model.MilestoneProgress{}}
	for _, v := range m.issues {
		if !issueInScope(v, scope) {
			continue
		}
		if v.Kind == model.IssueMilestone {
			selected := m.issues[id]
			if id > 0 && v.ID != id && !slices.Contains(selected.Milestones, v.ID) {
				continue
			}
			v = v.Clone()
			v.Body = ""
			v.History = nil
			row := model.MilestoneProgress{Issue: v}
			if id == 0 || v.ID == id {
				row.Counts = &model.IssueCounts{}
			}
			out.Milestones = append(out.Milestones, row)
		}
	}
	return out.Milestones
}

func (m *runMemory) leaseAgents(ctx context.Context, scope stateport.IssueScope, now time.Time) (map[string]model.OnlineAgent, []stateport.AgentClaim) {
	work := map[int64]model.IssueLock{}
	var claims []stateport.AgentClaim
	for _, v := range m.issues {
		if !issueInScope(v, scope) {
			continue
		}
		v = m.withIssueWork(ctx, v, scope, now)
		if v.Lock != nil && v.Lock.Live(now) {
			work[v.ID] = *v.Lock
			if v.Lock.SessionRef != "" {
				claims = append(claims, stateport.AgentClaim{Issue: v.ID, Upstream: v.Upstream, Repo: v.Repo, Lock: *v.Lock})
			}
		}
	}
	return model.IssueAgents(work, now), claims
}

func (f *Runs) RunIssues(ctx context.Context, scope stateport.IssueScope, branch stateport.IssueBranch) ([]model.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "RunIssues", false); err != nil {
		return nil, err
	}
	out := []model.Issue{}
	for _, issue := range f.data.issues {
		if issueInScope(issue, scope) && issue.State == model.IssueOpen && issue.Repo == branch.Repo && issue.Branch == branch.Ref {
			out = append(out, model.Issue{ID: issue.ID, Title: issue.Title, ShortTitle: issue.ShortTitle})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if len(out) > 50 {
		out = out[:50]
	}
	return out, nil
}
