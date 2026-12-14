package service_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// Exercise the review's MCP claim/update with a different transport vendor.
func TestReviewDeclaredVendorMCPAggregation(t *testing.T) {
	for i, page := range declaredVendorMCPPages(t) {
		vendor := []string{"gemini", "chatgpt"}[i]
		if len(page.Issues) != 1 || page.Issues[0].Lock == nil {
			t.Fatal("missing MCP claim", page)
		}
		t.Logf("declared=%q, issue row vendor=%q, workspace agents=%+v", vendor, page.Issues[0].Lock.Vendor, page.Agents)
		if page.Issues[0].Lock.Vendor != vendor || page.Agents == nil || page.Agents.Count != 1 || !reflect.DeepEqual(page.Agents.ByVendor, map[string]int{vendor: 1}) {
			t.Error("transport replaced the recorded worker vendor")
		}
	}
}

func declaredVendorMCPPages(t *testing.T) []apicontract.IssuePage {
	t.Helper()
	p := people(t)
	p.f.offset.Add(int64(8*time.Hour + 22*time.Minute))
	m := newLeaseMCP(t, p)
	issue := createTask(t, p, "origin", "Declared worker and MCP transport differ")
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientInfoMeta] = json.RawMessage(`{"name":"unrecognized-transport","version":"1"}`)
	m.callWithMetadata("issue_lock", apicontract.IssueLockArgs{ID: issue.ID, Agent: "lane", Host: "node", Vendor: "gemini"}, meta)
	read := func() apicontract.IssuePage {
		var page apicontract.IssuePage
		if err := json.Unmarshal(m.callWithMetadata("issue_list", apicontract.IssueListArgs{Workspace: true}, meta), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	pages := []apicontract.IssuePage{read()}
	m.callWithMetadata("issue_update", apicontract.IssueUpdateArgs{ID: issue.ID, Agent: "lane", Host: "node", Vendor: "chatgpt"}, meta)
	return append(pages, read())
}

// Export the real producer's responses, not a separately merged browser mock.
func TestVendorPresenceBrowserFixture(t *testing.T) {
	path := os.Getenv("OBERTH_VENDOR_PRESENCE_FIXTURE")
	if path == "" {
		t.Skip("browser fixture output not requested")
	}
	pages := declaredVendorMCPPages(t)
	multiple := multiClaimVendorMCPPages(t)
	pages = append(pages, multiple[len(multiple)-1])
	raw, err := json.Marshal(pages)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

type declaredVendorPresence struct {
	issuePresenceFixture
	agents map[string]string
}

func (p declaredVendorPresence) LiveAgents(actor.Actor, time.Time) map[string]string {
	return maps.Clone(p.agents)
}

func TestReviewDeclaredVendorPresencePrecedence(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		for _, vendor := range []string{"gemini", "other", ""} {
			t.Run(fmt.Sprint(real)+"/"+vendor, func(t *testing.T) {
				t.Parallel()
				checkDeclaredVendorPresence(t, real, vendor)
			})
		}
	}
}

func checkDeclaredVendorPresence(t *testing.T, real bool, vendor string) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	issue := createTask(t, p, "origin", "Declared worker")
	leaseClaim(t, p, workerCaller(), apicontract.IssueLockArgs{ID: issue.ID, Agent: "lane", Host: "node", Vendor: vendor})
	key := (model.IssueSession{Owner: "worker", Agent: "lane", Host: "node"}).Key()
	presence := declaredVendorPresence{agents: map[string]string{key: "claude", (model.IssueSession{Owner: "worker", Agent: "observer", Host: "node"}).Key(): "chatgpt"}}
	ctx := apicontract.WithAgentPresence(t.Context(), presence)
	want := vendor
	if want == "" {
		want = "other"
	}
	for _, query := range []string{"", "unmatched"} {
		call, err := p.f.s.PrepareIssueList(ctx, workerCaller(), apicontract.IssueListArgs{Workspace: true, Query: query})
		page, err := execute(ctx, call, err)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("declared lease vendor=%q, agents=%+v", vendor, page.Agents)
		if page.Agents == nil || page.Agents.Count != 1 || !reflect.DeepEqual(page.Agents.ByVendor, map[string]int{want: 1}) {
			t.Error("claim vendor precedence or transport-only exclusion changed", page.Agents)
		}
	}
}
