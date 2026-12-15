package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueFilterMilestoneUnionPaging(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			ids := workspaceSeed(t, p)
			q := apicontract.IssueListArgs{Milestones: []int64{ids[0], ids[0] + 1, 0}, Limit: 1}
			first := workspaceRead(t, p, q)
			if first.Total != 2 || first.Counts.Closed != 1 || len(first.Issues) != 1 || first.Issues[0].ID != ids[2] || first.NextBefore != ids[2] {
				t.Fatalf("union first page: %+v", first)
			}
			q.Before = first.NextBefore
			second := workspaceRead(t, p, q)
			if second.Total != 2 || second.Offset != 1 || len(second.Issues) != 1 || second.Issues[0].ID != ids[1] {
				t.Fatalf("union second page: %+v", second)
			}
			checkIssueScopeUnion(t, p, ids, q)
		})
	}
}

func checkIssueScopeUnion(t *testing.T, p *peopleFixture, ids [3]int64, q apicontract.IssueListArgs) {
	t.Helper()
	q.Before = 0
	q.Milestones = []int64{ids[0] + 1, 0}
	narrow := workspaceRead(t, p, q)
	if narrow.Total != 2 || narrow.Counts.Closed != 0 {
		t.Fatalf("child and unassigned widened to parent: %+v", narrow)
	}
	q.Milestones = []int64{ids[0], ids[0] + 1}
	assigned := workspaceRead(t, p, q)
	if assigned.Total != 1 || assigned.Counts.Closed != 1 || assigned.Issues[0].ID != ids[1] {
		t.Fatalf("overlapping parents widened to unassigned: %+v", assigned)
	}
	q.Query = "MEMBER"
	match := workspaceRead(t, p, q)
	if match.Total != 1 || len(match.Issues) != 1 || match.Issues[0].ID != ids[1] {
		t.Fatalf("union text query: %+v", match)
	}
}

func TestIssueFilterMilestoneUnionHTTP(t *testing.T) {
	p := issueUpstreamPeople(t, true)
	ids := workspaceSeed(t, p)
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	path := fmt.Sprintf("/api/issues?milestones=%d,0&query=MEMBER&workspace=true", ids[0])
	request := httptest.NewRequest("GET", path, nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var page apicontract.IssuePage
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Issues) != 1 || page.Issues[0].ID != ids[1] {
		t.Fatalf("HTTP integer array selectors: %+v", page)
	}
}

func TestIssueFilterMilestoneUnionRejectsMixedSelectors(t *testing.T) {
	p := people(t)
	for _, q := range []apicontract.IssueListArgs{
		{Milestones: []int64{-1}}, {Milestones: []int64{1}, Milestone: 1}, {Milestones: []int64{0}, Unassigned: true},
	} {
		call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), q)
		if err == nil || call != nil {
			t.Fatalf("mixed selectors accepted: %+v", q)
		}
	}
}
