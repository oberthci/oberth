package service_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueCursorRestartsAfterAnchorCloses(t *testing.T) {
	p := issueUpstreamPeople(t, true)
	var anchorID, anchorRevision int64
	for i := 1; i <= 60; i++ {
		row := createTask(t, p, "origin", "Fixture task")
		if i == 11 {
			anchorID, anchorRevision = row.ID, row.Revision
		}
	}
	server := issueCursorServer(t, p)
	var first apicontract.IssuePage
	readListWire(t, server, "/api/issues?view=open", &first)
	if first.NextBefore != anchorID {
		t.Fatalf("fixture anchor=%d, first cursor=%d", anchorID, first.NextBefore)
	}
	closeCursorAnchor(t, p, anchorID, anchorRevision)
	assertIssueCursorRestart(t, server, anchorID, first.Issues[0].ID)
}

func assertIssueCursorRestart(t *testing.T, server *api.Server, anchor, newest int64) {
	t.Helper()
	for _, name := range []string{"before", "after"} {
		var http apicontract.IssuePage
		readListWire(t, server, fmt.Sprintf("/api/issues?view=open&%s=%d", name, anchor), &http)
		mcp := mcpIssueCursorPage(t, server, fmt.Sprintf("{\"view\":\"open\",\"%s\":%d}", name, anchor))
		for _, page := range []apicontract.IssuePage{http, mcp} {
			if page.Offset != 0 || page.Total != 59 || len(page.Issues) != 50 || page.Issues[0].ID != newest || page.NextBefore == 0 || page.NextAfter != 0 {
				t.Fatalf("stale %s cursor did not restart: offset=%d total=%d rows=%d before=%d after=%d", name, page.Offset, page.Total, len(page.Issues), page.NextBefore, page.NextAfter)
			}
		}
		var older apicontract.IssuePage
		readListWire(t, server, fmt.Sprintf("/api/issues?view=open&before=%d", http.NextBefore), &older)
		if len(older.Issues) != 9 || older.Offset != 50 {
			t.Fatalf("lost rows after restart: offset=%d rows=%d", older.Offset, len(older.Issues))
		}
	}
}

func TestMilestoneCursorRestartsAfterAnchorCloses(t *testing.T) {
	p := issueUpstreamPeople(t, true)
	older := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Older fixture milestone", Kind: "milestone", Upstream: "origin"})
	anchor := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Newer fixture milestone", Kind: "milestone", Upstream: "origin"})
	server := issueCursorServer(t, p)
	var first apicontract.IssuePage
	readListWire(t, server, "/api/issues?workspace=true&milestone_state=open&milestone_limit=1", &first)
	if first.MilestoneNextBefore != anchor.ID {
		t.Fatalf("fixture anchor=%d, first cursor=%d", anchor.ID, first.MilestoneNextBefore)
	}
	closeCursorAnchor(t, p, anchor.ID, anchor.Revision)
	for _, name := range []string{"milestone_before", "milestone_after"} {
		var http apicontract.IssuePage
		readListWire(t, server, fmt.Sprintf("/api/issues?workspace=true&milestone_state=open&milestone_limit=1&%s=%d", name, anchor.ID), &http)
		mcp := mcpIssueCursorPage(t, server, fmt.Sprintf("{\"workspace\":true,\"milestone_state\":\"open\",\"milestone_limit\":1,\"%s\":%d}", name, anchor.ID))
		for _, page := range []apicontract.IssuePage{http, mcp} {
			assertMilestoneCursorRestart(t, page, older.ID)
		}
	}
}

func assertMilestoneCursorRestart(t *testing.T, page apicontract.IssuePage, oldest int64) {
	t.Helper()
	if page.MilestonesOffset == nil || *page.MilestonesOffset != 0 || page.MilestonesTotal == nil || *page.MilestonesTotal != 1 {
		t.Fatalf("stale milestone cursor did not reset its offset and total: %+v", page)
	}
	if page.Milestones == nil || len(*page.Milestones) != 1 || (*page.Milestones)[0].ID != oldest {
		t.Fatalf("stale milestone cursor dropped the remaining row: %+v", page.Milestones)
	}
}

func issueCursorServer(t *testing.T, p *peopleFixture) *api.Server {
	t.Helper()
	who := adminCaller()
	who.CredentialID = "test-credential"
	return serviceHTTPServer(t, p.f, apifake.NewAuth(who))
}

func closeCursorAnchor(t *testing.T, p *peopleFixture, id, revision int64) {
	t.Helper()
	if err := p.f.c.People.Issues.CloseIssue(t.Context(), stateport.Action{Actor: admin().Identity}, stateport.IssueClose{ID: id, Revision: revision}); err != nil {
		t.Fatal(err)
	}
}

func mcpIssueCursorPage(t *testing.T, server *api.Server, args string) apicontract.IssuePage {
	t.Helper()
	raw := scopeMCPBody(t, scopedMCPRequest(server, "issue_list", args))
	var page apicontract.IssuePage
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		t.Fatal(err, raw)
	}
	return page
}
