package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHTTPUpstreamIssuePagesIntersectAuthority(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			t.Parallel()
			p := issueUpstreamPeople(t, real)
			registerIssueUpstream(t, p, "private")
			for range 60 {
				createTask(t, p, "origin", "visible")
			}
			for range 65 {
				createTask(t, p, "private", "hidden")
			}
			if _, err := p.f.c.People.Issues.CreateIssue(t.Context(), stateport.Action{Actor: admin().Identity}, model.Issue{Kind: model.IssueManual, Title: "installation task"}); err != nil {
				t.Fatal(err)
			}
			for _, test := range []upstreamIssuePageCase{
				{"all", "", adminCaller(), 126, 50, 126, 77, 0, 77, 0},
				{"origin first", "&upstreams=origin", adminCaller(), 61, 50, 126, 12, 0, 12, 0},
				{"origin older", "&upstreams=origin&before=12", adminCaller(), 61, 11, 11, 1, 50, 0, 11},
				{"origin newer", "&upstreams=origin&after=11", adminCaller(), 61, 50, 126, 12, 0, 12, 0},
				{"none keeps authorized global", "&upstreams=", adminCaller(), 1, 1, 126, 126, 0, 0, 0},
				{"unknown cannot broaden", "&upstreams=absent", workerCaller(), 0, 0, 0, 0, 0, 0, 0},
				{"unauthorized cannot broaden", "&upstreams=private", workerCaller(), 0, 0, 0, 0, 0, 0, 0},
				{"union intersects authority", "&upstreams=origin,private", workerCaller(), 60, 50, 60, 11, 0, 11, 0},
				{"none hides unauthorized global", "&upstreams=", workerCaller(), 0, 0, 0, 0, 0, 0, 0},
			} {
				t.Run(test.name, func(t *testing.T) {
					t.Parallel()
					page := readUpstreamIssuePage(t, p, test.who, test.query)
					assertUpstreamIssuePage(t, page, test)
				})
			}
		})
	}
}

type upstreamIssuePageCase struct {
	name, query   string
	who           apicontract.Caller
	total, rows   int
	first, last   int64
	offset        int
	before, after int64
}

func readUpstreamIssuePage(t *testing.T, p *peopleFixture, who apicontract.Caller, query string) apicontract.IssuePage {
	t.Helper()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	request := httptest.NewRequest("GET", "/api/issues?limit=50"+query, nil)
	request.Header.Set("Authorization", "Bearer valid")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var page apicontract.IssuePage
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func assertUpstreamIssuePage(t *testing.T, page apicontract.IssuePage, want upstreamIssuePageCase) {
	t.Helper()
	if page.Total != want.total || !reflect.DeepEqual(page.Counts.Views, todoCounts(want.total).Views) || !reflect.DeepEqual(page.Counts.Priorities, todoCounts(want.total).Priorities) || len(page.Issues) != want.rows {
		t.Fatal("scope must precede counts and paging", page.Total, page.Counts, len(page.Issues))
	}
	if want.rows > 0 && (page.Issues[0].ID != want.first || page.Issues[want.rows-1].ID != want.last) {
		t.Fatal("wrong scoped page", page.Issues[0].ID, page.Issues[want.rows-1].ID)
	}
	if [3]int64{int64(page.Offset), page.NextBefore, page.NextAfter} != [3]int64{int64(want.offset), want.before, want.after} {
		t.Fatal("wrong scoped position", page.Offset, page.NextBefore, page.NextAfter)
	}
}

func TestHTTPUpstreamCountsIntersectAuthority(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "private", Name: "team/hidden", Canonical: "private/team/hidden"})
	for i := 1; i <= 110; i++ {
		r.ID = fmt.Sprintf("%032x", i)
		r.Repo = "private/team/hidden"
		f.store.native.SeedRun(r)
	}
	for _, test := range []struct {
		selection *string
		who       apicontract.Caller
		want      int
	}{
		{nil, workerCaller(), 1}, {new("*"), workerCaller(), 1}, {new("origin"), workerCaller(), 1},
		{new("origin,private"), workerCaller(), 1}, {new("private"), workerCaller(), 0},
		{new(""), adminCaller(), 0}, {new("absent"), adminCaller(), 0}, {new("private"), adminCaller(), 110},
	} {
		call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), test.who, apicontract.UpstreamViewArgs{Upstreams: test.selection})
		got, err := execute(t.Context(), call, err)
		if err != nil || got.Running != test.want {
			t.Fatal("counts must narrow authorized scope", test.selection, got, err)
		}
	}
}

func TestHTTPUpstreamQueriesRejectMalformedNames(t *testing.T) {
	p := issueUpstreamPeople(t, true)
	who := adminCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	for _, path := range []string{"/api/issues?upstreams=origin,,private", "/api/runs/counts?upstreams=origin/other", "/api/issues?upstreams=*,origin"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer valid")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != 400 {
			t.Fatal("malformed upstream query accepted", path, response.Code)
		}
	}
}

func todoCounts(n int) model.IssueCounts {
	c := model.IssueCounts{}
	c.CountIssue(model.IssueViewTodo, n)
	c.CountPriority(model.IssueViewTodo, model.IssueMedium, n)
	return c
}
