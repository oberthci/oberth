package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestIssuePriorityService(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkIssuePriorityService(t, real) })
	}
}

func checkIssuePriorityService(t *testing.T, real bool) {
	t.Helper()
	p := issueUpstreamPeople(t, real)
	rows := []model.Issue{}
	for _, priority := range []*string{nil, new("high"), new("low")} {
		call, err := p.f.s.PrepareIssueCreate(t.Context(), workerCaller(), apicontract.IssueCreateArgs{Title: "Priority sample", Body: new("Description"), Upstream: "origin", Priority: priority})
		result, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, *result.Issue)
	}
	if rows[0].Priority != model.IssueMedium {
		t.Fatal("missing priority was not medium", rows[0])
	}
	checkPriorityPaging(t, p, rows)
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: rows[2].ID, Priority: new("high")})
	updated, err := execute(t.Context(), call, err)
	if err != nil || updated.Issue.Priority != model.IssueHigh {
		t.Fatal(updated, err)
	}
	checkPriorityRefusals(t, p, rows[0].ID)
}

func checkPriorityPaging(t *testing.T, p *peopleFixture, rows []model.Issue) {
	t.Helper()
	page, ids := listIssueIDs(t, p, apicontract.IssueListArgs{Priority: "high,medium", Limit: 1})
	if !slices.Equal(ids, []int64{rows[1].ID}) || page.Counts.Priorities["high"] != 1 || page.Counts.Priorities["medium"] != 1 || page.Counts.Priorities["low"] != 1 || page.Total != 2 || page.NextBefore == 0 {
		t.Fatal("priority paging/counts", page)
	}
	_, ids = listIssueIDs(t, p, apicontract.IssueListArgs{Priority: "high,medium", Limit: 1, Before: page.NextBefore})
	if !slices.Equal(ids, []int64{rows[0].ID}) {
		t.Fatal("priority cursor dropped", ids)
	}
}

func checkPriorityRefusals(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	for _, invalid := range []string{"urgent", "HIGH", ""} {
		call, err := p.f.s.PrepareIssueCreate(t.Context(), workerCaller(), apicontract.IssueCreateArgs{Title: "Invalid", Body: new("Body"), Upstream: "origin", Priority: &invalid})
		_, err = execute(t.Context(), call, err)
		requireCode(t, err, publicerr.InvalidInput)
		call, err = p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: id, Priority: &invalid})
		_, err = execute(t.Context(), call, err)
		requireCode(t, err, publicerr.InvalidInput)
	}
	_, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{Priority: "high,urgent"})
	requireCode(t, err, publicerr.InvalidInput)
}

func TestIssuePriorityMCPService(t *testing.T) {
	p := people(t)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	created := milestoneMCPResult(t, server, "issue_create", `{"title":"Priority sample","body":"Body","priority":"low"}`)
	if created.Issue.Priority != model.IssueLow {
		t.Fatal(created)
	}
	updated := milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"priority":"high"}`, created.ID))
	if updated.Issue.Priority != model.IssueHigh {
		t.Fatal(updated)
	}
	got := readMCPMilestoneIssue(t, server, created.ID)
	if got.Priority != model.IssueHigh {
		t.Fatal(got)
	}
}

func priorityRESTWrite(t *testing.T, server *api.Server, path, body string) apicontract.IssueResult {
	t.Helper()
	request := httptest.NewRequest("POST", path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var result apicontract.IssueResult
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Issue == nil {
		t.Fatal("REST issue write", response.Body.String(), err)
	}
	return result
}

func TestIssuePriorityRESTService(t *testing.T) {
	p := people(t)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	first := priorityRESTWrite(t, server, "/api/issues", `{"title":"Default example","body":"Body"}`)
	if first.Issue.Priority != model.IssueMedium {
		t.Fatal("REST default", first)
	}
	second := priorityRESTWrite(t, server, "/api/issues", `{"title":"Priority example","body":"Body","priority":"high"}`)
	second = priorityRESTWrite(t, server, "/api/issues/update", fmt.Sprintf(`{"id":%d,"priority":"low"}`, second.ID))
	if second.Issue.Priority != model.IssueLow {
		t.Fatal("REST update", second)
	}
	page := readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), "&priority=high,medium")
	if len(page.Issues) != 1 || page.Issues[0].ID != first.ID || page.Counts.Priorities["medium"] != 1 || page.Counts.Priorities["low"] != 1 {
		t.Fatal("REST priority page", page)
	}
	page = readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), "&priority=low")
	if len(page.Issues) != 1 || page.Issues[0].ID != second.ID || page.Counts.Priorities["low"] != 1 {
		t.Fatal("REST low page", page)
	}
}
