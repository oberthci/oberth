package api_test

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// browserNow is the example browser's fixed clock.
func browserNow() time.Time { return time.Date(2026, 11, 16, 20, 22, 0, 0, time.UTC) }

// exampleIssues are the issue list's fixed records, newest last: 64 open
// across the work statuses and 8 closed, in three repositories, one
// upstream and the installation. #70 is an active issue three hours
// untouched, #68 a todo 26 hours untouched (both stale under 24h and 2h),
// an agent holds #71's lock for three more minutes, and #65's title is too
// long for one line.
func exampleIssues() []model.Issue {
	titles := []string{"Flaky timeout in the cache warm-up", "Retry the forge push after a refused ref", "Document the release route for tags", "Shorten the admission refusal text", "Index the run list by repository", "Release notes miss the image digest", "Log tail drops the last partial line", "Schedule pause survives an upgrade"}
	places := []struct{ upstream, repo string }{{"origin", "origin/team/api"}, {"origin", "origin/team/web"}, {"mirror", "mirror/tools/cli"}, {"origin", ""}, {"", ""}}
	now, out := browserNow(), []model.Issue{}
	for id := int64(1); id <= 72; id++ {
		place := places[id%5]
		v := model.Issue{Priority: model.IssueMedium, ID: id, Revision: 1, Kind: model.IssueManual, Title: titles[id%8], State: model.IssueOpen, Upstream: place.upstream, Repo: place.repo, Occurrences: 1, UpdatedAt: now.Add(-time.Duration(73-id) * 20 * time.Minute)}
		if id%9 == 3 {
			v.State, v.ClosedAt = model.IssueClosed, new(v.UpdatedAt)
		}
		if id%6 == 1 {
			v.Kind, v.Branch, v.Occurrences = model.IssueCI, "main", 3
		}
		out = append(out, v)
	}
	out[69].UpdatedAt = now.Add(-3 * time.Hour)
	out[69].LastWorker = &model.IssueLock{Agent: "previous-worker", Owner: "previous-worker", EndedAt: new(now.Add(-3 * time.Hour)), ExpiresAt: now.Add(-3 * time.Hour)}
	out[67].UpdatedAt = now.Add(-26 * time.Hour)
	out[70].Lock = &model.IssueLock{Owner: "agent-b", Agent: "agent-b", Vendor: "chatgpt", Host: "builder", Account: "dev*@ex*.com", AcquiredAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(3 * time.Minute)}
	out[64].Title = "Retry the forge push after a refused ref when the remote rejects the pack because a protected branch rule changed between the fetch and the push"
	out[41].Title, out[41].Lock = "Flaky test in pkg/check", &model.IssueLock{Owner: "editor", Agent: "editor", ExpiresAt: now.Add(5 * time.Minute)}
	for i := range out {
		out[i].CreatedAt = out[i].UpdatedAt.Add(-time.Hour)
		out[i].View = out[i].WorkspaceView(now)
	}
	return out
}

// exampleIssueList pages the fixed issues as issue_list does: counts over the
// query's matches, the chosen filter newest first, and a cursor each way.
func exampleIssueList(issues []model.Issue) apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage] {
	return func(_ context.Context, _ apicontract.Caller, q apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
		return func(context.Context) (apicontract.IssuePage, error) {
			page, selected := apicontract.IssuePage{Issues: []model.Issue{}}, []model.Issue{}
			filter := model.IssueFilter{View: q.View, State: q.State, Priority: q.Priority}
			priority := filter.ForPriorityCounts()
			page.Counts.CountPriority("", 0)
			for i := len(issues) - 1; i >= 0; i-- {
				v := issues[i]
				v.View = v.WorkspaceView(browserNow())
				if !exampleIssueMatches(v, q) {
					continue
				}
				if exampleIssueSelected(v, priority) {
					page.Counts.CountPriority(v.Priority, 1)
				}
				if !filter.IncludesViewPriority(v.View, v.Priority) {
					continue
				}
				exampleCount(&page.Counts, v)
				if exampleIssueSelected(v, filter) {
					selected = append(selected, v)
				}
			}
			if q.Workspace {
				// The fixed example has no milestones: every counted issue is unassigned.
				page.Workspace = &model.IssueWorkspace{Milestones: []model.MilestoneProgress{}, Counts: page.Counts, Unassigned: page.Counts}
			}
			examplePage(&page, selected, q)
			return page, nil
		}, nil
	}
}

func exampleIssueMatches(v model.Issue, q apicontract.IssueListArgs) bool {
	if q.Milestone > 0 || len(q.Milestones) > 0 && !slices.Contains(q.Milestones, int64(0)) {
		return false
	}
	if q.Repo != "" && q.Repo != v.Repo || q.Label != "" && !slices.Contains(v.Labels, q.Label) {
		return false
	}
	return strings.Contains(strings.ToLower("#"+strconv.FormatInt(v.ID, 10)+" "+v.Title+" "+v.Body+" "+v.Repo+" "+strings.Join(v.Labels, " ")), strings.ToLower(q.Query))
}

func exampleIssueSelected(v model.Issue, f model.IssueFilter) bool {
	return f.MatchesView(v.View) && f.MatchesState(string(v.State)) &&
		(f.View != model.IssueViewInProgress || v.Lock != nil && v.Lock.Live(browserNow()))
}

// examplePage cuts the newest-first selection at the request's cursor.
func examplePage(page *apicontract.IssuePage, selected []model.Issue, q apicontract.IssueListArgs) {
	start, end := 0, len(selected)
	if q.After > 0 {
		end = 0
	}
	for i, v := range selected {
		if q.Before > 0 && v.ID >= q.Before {
			start = i + 1
		}
		if q.After > 0 && v.ID > q.After {
			end = i + 1
		}
	}
	if q.After > 0 {
		start = max(0, end-q.Limit)
	}
	page.Issues = append(page.Issues, selected[start:min(end, start+q.Limit)]...)
	page.Total, page.Offset = len(selected), start
	if n := len(page.Issues); n > 0 && start > 0 {
		page.NextAfter = page.Issues[0].ID
	}
	if n := len(page.Issues); n > 0 && start+n < len(selected) {
		page.NextBefore = page.Issues[n-1].ID
	}
}

func exampleCount(c *model.IssueCounts, v model.Issue) {
	c.CountIssue(v.View, 1)
	if v.Lock != nil && v.Lock.Live(browserNow()) {
		c.AddAgent(v.Lock.Session().AgentKey())
	}
}

func exampleIssueView(issues []model.Issue) apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage] {
	return func(ctx context.Context, who apicontract.Caller, q apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
		selected := issues
		if q.Upstreams != nil {
			selected = []model.Issue{}
			for _, issue := range issues {
				if issue.Upstream == "" || slices.Contains(q.Upstreams, issue.Upstream) {
					selected = append(selected, issue)
				}
			}
		}
		read, err := exampleIssueList(selected)(ctx, who, q)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (apicontract.IssuePage, error) {
			page, err := read(ctx)
			work := map[int64]model.IssueLock{}
			for _, issue := range selected {
				if issue.Lock != nil {
					work[issue.ID] = *issue.Lock
				}
			}
			online := model.OnlineAgents(model.IssueAgents(work, browserNow()), q.Workspace && who.PassiveRead)
			page.Agents = &online
			return page, err
		}, nil
	}
}

func TestUIExampleIssuesWorkspace(t *testing.T) {
	for _, workspace := range []bool{false, true} {
		for _, upstreams := range [][]string{nil, {"origin"}, {"mirror"}} {
			q := apicontract.IssueListArgs{Workspace: workspace, State: "open", View: "open", Limit: 1, Upstreams: upstreams}
			call, err := exampleIssueView(exampleIssues())(context.Background(), apicontract.Caller{}, q)
			if err != nil {
				t.Fatal(err)
			}
			page, err := call(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			assertExampleIssueWorkspace(t, page, workspace)
		}
	}
}

func TestUIExampleClosedPriorityFacets(t *testing.T) {
	for _, selection := range []struct {
		priority string
		total    int
	}{{"medium", 8}, {"low", 0}, {"none", 0}} {
		call, err := exampleIssueView(exampleIssues())(t.Context(), apicontract.Caller{},
			apicontract.IssueListArgs{View: model.IssueViewClosed, Priority: selection.priority, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		page, err := call(t.Context())
		if err != nil || page.Total != selection.total || page.Counts.Priorities["medium"] != 8 {
			t.Fatalf("closed priority %q: total %d, counts %v, error %v", selection.priority, page.Total, page.Counts.Priorities, err)
		}
	}
}

func assertExampleIssueWorkspace(t *testing.T, page apicontract.IssuePage, requested bool) {
	t.Helper()
	if !requested {
		if page.Workspace != nil {
			t.Fatal("unrequested workspace")
		}
		return
	}
	if page.Workspace == nil {
		t.Fatal("example issues must include the requested workspace")
	}
	if page.Workspace.Milestones == nil || len(page.Workspace.Milestones) != 0 {
		t.Fatal("example has no milestones")
	}
	if !reflect.DeepEqual(page.Workspace.Counts, page.Counts) || !reflect.DeepEqual(page.Workspace.Unassigned, page.Counts) {
		t.Fatal("workspace must count every unassigned match before paging")
	}
	if len(page.Issues) != 1 || page.Workspace.Counts.Open <= 1 {
		t.Fatal("workspace must not count just one page")
	}
}
