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
	now := f.clock()
	candidates := []model.Issue{}
	for _, v := range f.data.issues {
		if issueInScope(v, scope) {
			candidates = append(candidates, f.data.withIssueWork(ctx, v.Clone(), scope, now))
		}
	}
	page := f.data.issuePage(candidates, q, now)
	page.LeaseAgents, page.AgentClaims = f.data.leaseAgents(ctx, scope, now)
	if q.Workspace {
		page.Workspace = f.data.issueWorkspace(ctx, scope, q, now)
	}
	return page, nil
}

func validIssueListSelectors(q model.IssueFilter) bool {
	return q.ValidatePriority() == nil && model.ValidIssueView(q.View) && q.ValidMilestonePaging() && q.ValidMilestones() && q.Limit >= 1 && q.Before >= 0 && q.After >= 0 && (q.Before == 0 || q.After == 0)
}

func (m *runMemory) issuePage(set []model.Issue, q model.IssueFilter, now time.Time) stateport.IssuePage {
	page := stateport.IssuePage{Issues: []model.Issue{}, MilestoneCounts: map[int64]model.IssueMilestoneCount{0: {}}}
	page.Counts.CountIssue(model.IssueViewOpen, 0)
	page.Counts.CountPriority("", "", 0)
	suggestions := model.NewIssueSuggestionSet()
	priorityFilter := q
	if q.View == model.IssueViewBacklog {
		priorityFilter.View = model.IssueViewOpen
	}
	for _, v := range set {
		if v.Kind == model.IssueMilestone {
			page.MilestoneCounts[v.ID] = model.IssueMilestoneCount{}
		}
	}
	keys := []model.IssueListOrder{}
	selected := map[int64]model.Issue{}
	for _, v := range set {
		v.View = v.WorkspaceView(now)
		v.ObserveListWork()
		inView := issueSelected(v, q)
		priority := q.IncludesViewPriority(v.View, v.Priority)
		addIssueSuggestions(suggestions, v)
		m.countIssueFacets(page.MilestoneCounts, v, q, inView && priority)
		if !m.issueInSet(v, q) {
			continue
		}
		addIssueFacetCounts(&page.Counts, v, priorityFilter, priority)
		if priority && inView {
			keys = append(keys, v.ListOrder())
			selected[v.ID] = v
		}
	}
	slices.SortFunc(keys, q.CompareListOrder)
	ids := make([]int64, len(keys))
	for i, key := range keys {
		ids[i] = key.ID
	}
	start, end := model.IssueListWindow(ids, q)
	page.Total, page.Offset = len(ids), start
	page.Suggestions = suggestions.Values()
	for _, id := range ids[start:end] {
		page.Issues = append(page.Issues, selected[id])
	}
	return page
}

func addIssueFacetCounts(counts *model.IssueCounts, v model.Issue, priorityFilter model.IssueFilter, priority bool) {
	if priority {
		counts.CountIssue(v.View, 1)
	}
	if issueSelected(v, priorityFilter) {
		counts.CountPriority("", v.Priority, 1)
	}
}

func addIssueSuggestions(suggestions model.IssueSuggestionSet, v model.Issue) {
	if v.Kind == model.IssueMilestone {
		return
	}
	worker := v.Lock
	if worker == nil {
		worker = v.LastWorker
	}
	label := ""
	if worker != nil {
		label = model.IssueWorkerLabel(worker)
	}
	suggestions.Add(v.View, v.Repo, v.Labels, label, v.RunAgent)
}

func (m *runMemory) countIssueFacets(facets map[int64]model.IssueMilestoneCount, v model.Issue, q model.IssueFilter, selected bool) {
	if v.Kind == model.IssueMilestone {
		return
	}
	match := selected && m.issueInSet(v, q.ForMilestoneCounts())
	for id, facet := range facets {
		if id == 0 && len(v.Milestones) != 0 || id != 0 && !m.inMilestone(v, id) {
			continue
		}
		facet.Total++
		if v.State == model.IssueClosed {
			facet.Done++
		}
		if match {
			facet.Count++
		}
		facets[id] = facet
	}
}

func countIssue(c *model.IssueCounts, v model.Issue, now time.Time) {
	c.CountIssue(v.View, 1)
	c.CountPriority(v.View, v.Priority, 1)
	if v.View == model.IssueViewInProgress && v.Lock != nil && v.Lock.Live(now) {
		c.AddAgent(v.Lock.Session().AgentKey())
	}
}

func (m *runMemory) issueWorkspace(ctx context.Context, scope stateport.IssueScope, q model.IssueFilter, now time.Time) *model.IssueWorkspace {
	out := &model.IssueWorkspace{Milestones: []model.MilestoneProgress{}}
	out.Milestones = m.workspaceMilestones(scope, q.WorkspaceMilestone)
	for _, v := range m.issues {
		v = m.withIssueWork(ctx, v, scope, now)
		v.View = v.WorkspaceView(now)
		if !m.workspaceIssue(v, scope, q) {
			continue
		}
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
	return issueInScope(v, scope) && q.IncludesViewPriority(v.View, v.Priority) && m.issueInSet(v, q.ForMilestoneCounts()) && (q.WorkspaceMilestone == 0 || m.inMilestone(v, q.WorkspaceMilestone))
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
