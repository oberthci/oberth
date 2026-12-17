package service_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueShortTitleMCPWritersAndReaders(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkShortTitleMCP(t, real) })
	}
}

func checkShortTitleMCP(t *testing.T, real bool) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	full := "Full invented task for checking transport"
	v := milestoneMCPResult(t, server, "issue_create", `{"title":"`+full+`","short_title":"Brief transport name","body":"Description","repo":"`+repository+`","branch":"topic"}`)
	if v.Issue.ShortTitle != "Brief transport name" || v.Issue.Title != full {
		t.Fatal("create lost authored name", v)
	}
	v = milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"expected_revision":%d,"short_title":"Updated transport name"}`, v.ID, v.Issue.Revision))
	got := readMCPMilestoneIssue(t, server, v.ID)
	if got.ShortTitle != "Updated transport name" || got.Title != full {
		t.Fatal("get lost full or short title", got)
	}
	checkShortTitleSearch(t, server, got)
	p.f.seed("failed")
	links := readRunIssueLinks(t, p)
	if len(links) != 1 || links[0].Title != full || links[0].ShortTitle != got.ShortTitle {
		t.Fatal("linked run issue lost names", links)
	}
	v = milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"short_title":""}`, v.ID))
	if v.Issue.ShortTitle != "" || v.Issue.Title != full {
		t.Fatal("clear changed full title")
	}
}

func TestIssueShortTitleServiceRefusals(t *testing.T) {
	p := people(t)
	q := apicontract.IssueCreateArgs{Title: "Invented task", ShortTitle: strings.Repeat("界", 61), Body: new(""), Upstream: "origin"}
	if call, err := p.f.s.PrepareIssueCreate(t.Context(), workerCaller(), q); err == nil || call != nil || !strings.Contains(err.Error(), "61") {
		t.Fatal("long create accepted or count missing", err)
	}
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Invented task", Upstream: "origin"})
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, ShortTitle: new(q.ShortTitle)})
	if err == nil {
		_, err = execute(t.Context(), call, nil)
	}
	if err == nil || !strings.Contains(err.Error(), "61") {
		t.Fatal("long update accepted or count missing", err)
	}
}

func TestIssueShortTitleImportAndExport(t *testing.T) {
	p := people(t)
	record := importRecord(42)
	record.ShortTitle = "Imported compact name"
	q := importArgs(t, record)
	if _, err := importCall(t, p, q); err != nil {
		t.Fatal(err)
	}
	call, err := p.f.s.PrepareIssueGet(t.Context(), adminCaller(), apicontract.IssueGetArgs{ID: 42})
	v, err := execute(t.Context(), call, err)
	if err != nil || v.ShortTitle != record.ShortTitle || v.Title != record.Title {
		t.Fatal("import lost authored title", err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var exported model.IssueImportRecord
	if err := json.Unmarshal(raw, &exported); err != nil || exported.ShortTitle != record.ShortTitle {
		t.Fatal("export lost authored short title", err)
	}
	record.ID = 43
	record.ShortTitle = strings.Repeat("界", 61)
	if _, err := importCall(t, p, importArgs(t, record)); err == nil || !strings.Contains(err.Error(), "61") {
		t.Fatal("invalid imported name accepted", err)
	}
}

func checkShortTitleSearch(t *testing.T, server *api.Server, got model.Issue) {
	t.Helper()
	for _, query := range []string{"Updated transport", "Full invented", "transport Description"} {
		body := scopeMCPBody(t, scopedMCPRequest(server, "issue_list", fmt.Sprintf(`{"query":%q}`, query)))
		response := scopedHTTPRequest(server, "GET", "/api/issues?query="+url.QueryEscape(query), "")
		if response.Code != 200 {
			t.Fatal("HTTP issue search refused", response.Code)
		}
		for _, raw := range []string{body, response.Body.String()} {
			var page apicontract.IssuePage
			if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Issues) != 1 || page.Issues[0].ShortTitle != got.ShortTitle || page.Issues[0].Title != got.Title {
				t.Fatal("list/search lost authored names", raw, err)
			}
		}
	}
}

func TestIssueShortTitleMCPRefusalsMatchCLIClient(t *testing.T) {
	p := people(t)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	remote := milestoneCLIClient(t, p, server)
	v := milestoneMCPResult(t, server, "issue_create", `{"title":"Invented task","body":"Description"}`)
	for _, tool := range []string{"issue_create", "issue_update"} {
		c := milestoneRefusalCase{name: tool, tool: tool, raw: fmt.Sprintf(`{"short_title":%q}`, strings.Repeat("界", 61)), reason: "short_title limit is 60 characters; got 61"}
		c.raw = milestoneRefusalArgs(t, c, v.ID)
		assertMCPMilestoneRefusal(t, server, remote, c)
		c = milestoneRefusalCase{name: tool + " invisible name", tool: tool, raw: `{"short_title":"\u200b"}`, reason: "short_title is invisible"}
		c.raw = milestoneRefusalArgs(t, c, v.ID)
		assertMCPMilestoneRefusal(t, server, remote, c)
	}
}

func TestIssueShortTitleMilestoneSummary(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Full invented plan", ShortTitle: "Brief plan", Kind: "milestone", Upstream: "origin"})
			child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Task", Upstream: "origin", Milestones: []int64{root.ID}})
			got, _ := readIssueDetail(t, p, child.ID)
			if got.MilestoneSummary == nil || got.MilestoneSummary.ShortTitle != "Brief plan" || got.MilestoneSummary.Title != root.Title {
				t.Fatal("milestone summary lost a name", got.MilestoneSummary)
			}
		})
	}
}
