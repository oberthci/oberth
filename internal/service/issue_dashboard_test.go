package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssuePanelMatchesListBeforePaging(t *testing.T) {
	p := people(t)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Phase one", Due: new("2027-01-01"), Kind: "milestone", Upstream: "origin"})
	child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Phase one tasks", Kind: "milestone", Upstream: "origin", Milestones: []int64{root.ID}})
	empty := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Empty phase", Kind: "milestone", Upstream: "origin", Milestones: []int64{root.ID}})
	other := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Other phase", Kind: "milestone", Upstream: "origin"})
	for _, membership := range [][]int64{{child.ID, other.ID}, {child.ID}, {other.ID}, nil} {
		createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Review checklist", Upstream: "origin", Milestones: membership})
	}
	who := milestoneHTTPCaller(false)
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	query := fmt.Sprintf("workspace=true&matching_milestones=true&view=open&limit=1&milestones=%d", child.ID)
	page := readIssuePanel(t, server, query)
	if page.Total != 2 || len(page.Issues) != 1 || page.MilestonesOmitted == nil || *page.MilestonesOmitted != 1 {
		t.Fatalf("issue selection and omitted milestones: %+v", page)
	}
	checkPanelCounts(t, page, []panelCount{{root.ID, 2}, {child.ID, 2}, {other.ID, 1}})
	page = readIssuePanel(t, server, query+fmt.Sprintf("&before=%d&milestone_limit=1&milestone_before=%d", page.NextBefore, root.ID))
	checkPanelCounts(t, page, []panelCount{{child.ID, 2}})
	catalog := readIssuePanel(t, server, "workspace=true")
	if catalog.MilestonesOmitted != nil || len(*catalog.Milestones) != 4 || !slices.ContainsFunc(*catalog.Milestones, func(row apicontract.IssueMilestoneRow) bool { return row.ID == empty.ID }) {
		t.Fatalf("workspace catalogue lost an empty milestone: %+v", *catalog.Milestones)
	}
}

type panelCount struct {
	id    int64
	count int
}

func checkPanelCounts(t *testing.T, page apicontract.IssuePage, want []panelCount) {
	t.Helper()
	var got []panelCount
	for _, row := range *page.Milestones {
		got = append(got, panelCount{row.ID, row.Count})
	}
	if page.Total != 2 || *page.MilestonesTotal != 3 || *page.MilestonesOmitted != 1 || *page.UnassignedCount != 0 || !slices.Equal(got, want) {
		t.Fatalf("filtered milestones: %+v, want %+v, unassigned: %d", got, want, *page.UnassignedCount)
	}
}

func readIssuePanel(t *testing.T, server *api.Server, query string, web ...bool) apicontract.IssuePage {
	t.Helper()
	var page apicontract.IssuePage
	request := httptest.NewRequest("GET", "/api/issues?"+query, nil)
	request.Header.Set("Authorization", "Bearer valid")
	if len(web) != 0 && web[0] {
		request.Header.Set("Oberth-Web-Priority-Defaults", "true")
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || response.Code != 200 {
		t.Fatalf("issue list: %d %s (%v)", response.Code, response.Body, err)
	}
	return page
}

func TestIssueListShowsLiveLeaseAgents(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "Inventory review")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	leaseClaim(t, p, bookingCaller(), apicontract.IssueLockArgs{ID: issue.ID, Agent: "original-holder"})
	t.Setenv("OBERTH_AGENT", "first-reviewer")
	first := startBookingBridge(t, handler, "anthropic", false)
	t.Setenv("OBERTH_AGENT", "second-reviewer")
	second := startBookingBridge(t, handler, "anthropic", false)
	check := func(want ...string) {
		t.Helper()
		page := issueBookingWire(t, handler, "/api/issues?workspace=true&view=in-progress")
		status := issueBookingWire(t, handler, "/api/issues?view=open&limit=1")
		if page.Total != 1 || page.Counts.Views["in-progress"] != 1 || len(page.Issues) != 1 || page.Issues[0].Agent != "original-holder" ||
			page.Agents.Count != len(want)+1 || page.Agents.Count != status.Agents.Count {
			t.Fatalf("issue or shared agent count: %+v, %v", page, status.Agents)
		}
		var names []string
		if agents := page.Issues[0].Agents; agents != nil {
			for _, row := range agents.Rows {
				names = append(names, row.Agent)
			}
		}
		if !reflect.DeepEqual(names, want) {
			t.Fatalf("lease agents %v, want %v", names, want)
		}
	}
	check("first-reviewer", "second-reviewer")
	first.close(t)
	check("second-reviewer")
	second.close(t)
	check()
}

func TestIssueWebPriorityRead(t *testing.T) {
	p := people(t)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Example milestone", Kind: "milestone", Upstream: "origin"})
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Visible task", Upstream: "origin", Milestones: []int64{root.ID}})
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Low task", Upstream: "origin", Priority: new("low")})
	who := milestoneHTTPCaller(false)
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	const dashboard = "view=open&workspace=true&matching_milestones=true"
	for _, tc := range []struct {
		query string
		want  dashboardPriority
	}{
		{dashboard, dashboardPriority{selection: model.IssuePrioritySelection{Selected: "high,medium", LowHidden: 1}, assigned: 1}},
		{dashboard + "&priority=low", dashboardPriority{selection: model.IssuePrioritySelection{Selected: "low"}, unassigned: 1, omitted: 1}},
	} {
		checkDashboardPriority(t, readIssuePanel(t, server, tc.query, true), tc.want)
	}
	rest := readIssuePanel(t, server, dashboard)
	tool, ids := listIssueIDs(t, p, apicontract.IssueListArgs{View: "open"})
	if rest.Total != 2 || len(ids) != 2 || rest.PrioritySelection != nil || tool.PrioritySelection != nil {
		t.Fatalf("unfiltered HTTP and tool reads: HTTP=%d tool=%v", rest.Total, ids)
	}
}

type dashboardPriority struct {
	selection                     model.IssuePrioritySelection
	assigned, unassigned, omitted int
}

func checkDashboardPriority(t *testing.T, page apicontract.IssuePage, want dashboardPriority) {
	t.Helper()
	if page.Total != 1 || len(page.Issues) != 1 || page.Counts.Views["open"] != 1 || page.Counts.Priorities["low"] != 1 {
		t.Errorf("web issue rows and counts: %+v", page)
	}
	if page.PrioritySelection == nil || *page.PrioritySelection != want.selection {
		t.Errorf("priority control has %+v, want %+v", page.PrioritySelection, want.selection)
	}
	assigned := 0
	for _, row := range *page.Milestones {
		assigned += row.Count
	}
	if assigned != want.assigned || *page.UnassignedCount != want.unassigned || *page.MilestonesOmitted != want.omitted {
		t.Errorf("milestone panel counts assigned=%d unassigned=%d omitted=%d", assigned, *page.UnassignedCount, *page.MilestonesOmitted)
	}
}
