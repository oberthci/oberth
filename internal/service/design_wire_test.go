package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueFacetWireRepeatableSelectors(t *testing.T) {
	p := issueUpstreamPeople(t, true)
	left := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Left milestone", Kind: "milestone", Upstream: "origin"})
	right := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Right milestone", Kind: "milestone", Upstream: "origin"})
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Invented task", Upstream: "origin",
		Milestones: []int64{right.ID}, Priority: new("high"), Labels: []string{"incoming", "repro"}})
	createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Other task", Upstream: "origin", Milestones: []int64{left.ID}, Labels: []string{"incoming"}})
	query := fmt.Sprintf("&workspace=true&milestones=%d&milestones=%d&label=coming&label=rep", left.ID, right.ID)
	page := readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), query)
	if page.Total != 1 || page.Issues[0].ID != issue.ID || page.Counts.Views["open"] != 1 ||
		page.Counts.Priorities["high"] != 1 || page.Milestones == nil || len(*page.Milestones) != 2 {
		t.Fatal("repeated HTTP selectors or facets changed", page)
	}
	none := readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), query+"&priority=none")
	if none.Total != 0 || none.Counts.Priorities["high"] != 1 || none.Counts.Views["open"] != 0 || len(none.Suggestions.Labels) != 2 {
		t.Fatal("priority none lost independent counts or suggestions", none)
	}
}

func TestRunFacetWireWithRepeatedReposAndToday(t *testing.T) {
	p := upstreamRuns(t)
	old := p.f.seed(stepmodel.RunFailed)
	old.ID, old.Sequence = "abcdef01000000000000000000000003", 0
	old.Ref = "refs/heads/copper"
	old.Diagnostic = &stepmodel.NativeDiagnostic{Evidence: "invented prior result"}
	cutoff := p.f.c.Now().Add(-time.Hour)
	old.FinishedAt = new(cutoff)
	p.f.store.native.SeedRun(old)
	newer := old
	newer.ID, newer.FinishedAt = "abcdef01000000000000000000000004", new(cutoff.Add(time.Minute))
	p.f.store.native.SeedRun(newer)

	who := adminCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	path := fmt.Sprintf("/api/runs?view=failed-today&since=%s&repo=%s&repo=%s&branch=copper&query=invented",
		cutoff.UTC().Format(time.RFC3339), repository, secondRepository)
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	var page apicontract.RunPage
	if err := json.Unmarshal(reply.Body.Bytes(), &page); err != nil || reply.Code != 200 {
		t.Fatal(reply.Code, err, reply.Body.String())
	}
	if page.Total != 2 || page.Counts.Views["failed-today"] != 2 || page.Counts.Repositories[repository] != 2 ||
		page.Runs[0].ID != newer.ID || len(page.Suggestions.Repos) != 2 {
		t.Fatal("failed-today omitted history on one branch or lost repo suggestions", page)
	}
}

func TestEmptyUpstreamSelectionAgreesAcrossLists(t *testing.T) {
	p := upstreamRuns(t)
	createTask(t, p, "origin", "Visible issue")
	createTask(t, p, "second", "Another visible issue")
	who := adminCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	for _, tc := range []struct {
		name, query string
		want        int
	}{
		{name: "omitted", want: 2},
		{name: "explicit empty", query: "&upstreams=", want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var runs apicontract.RunPage
			readListWire(t, server, "/api/runs?limit=50"+tc.query, &runs)
			runCounts := []int{runs.Total, len(runs.Runs), runs.Counts.Views["all"], len(runs.Suggestions.Repos), len(runs.Counts.Repositories)}
			if slices.ContainsFunc(runCounts, func(n int) bool { return n != tc.want }) {
				t.Errorf("run rows, suggestions and facets must agree: rows=%d total=%d counts=%+v suggestions=%+v",
					len(runs.Runs), runs.Total, runs.Counts, runs.Suggestions)
			}
			var counts apicontract.RunCounts
			readListWire(t, server, "/api/runs/counts?by_repo=true"+tc.query, &counts)
			if counts.Total == nil || *counts.Total != tc.want || counts.Repositories == nil || len(*counts.Repositories) != tc.want {
				t.Errorf("grouped counts disagree: %+v", counts)
			}
			var issues apicontract.IssuePage
			readListWire(t, server, "/api/issues?limit=50"+tc.query, &issues)
			if issues.Total != tc.want || len(issues.Issues) != tc.want || issues.Counts.Views["open"] != tc.want {
				t.Errorf("issue rows and counts must agree: rows=%d total=%d views=%v", len(issues.Issues), issues.Total, issues.Counts.Views)
			}
		})
	}
}

func readListWire(t *testing.T, server *api.Server, path string, out any) {
	t.Helper()
	reply := scopedHTTPRequest(server, "GET", path, "")
	if err := json.Unmarshal(reply.Body.Bytes(), out); err != nil || reply.Code != 200 {
		t.Fatal(path, reply.Code, err, reply.Body.String())
	}
}
