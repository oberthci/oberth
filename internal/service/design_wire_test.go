package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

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
	old.Ref, old.Detail = "refs/heads/copper", "invented prior result"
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
