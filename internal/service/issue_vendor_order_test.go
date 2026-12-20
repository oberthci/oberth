package service_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueVendorLatestLiveClaim(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		for _, order := range []string{"newer-high-id", "newer-low-id", "same-time"} {
			t.Run(fmt.Sprint(real)+"/"+order, func(t *testing.T) {
				t.Parallel()
				checkIssueVendorOrder(t, real, order)
			})
		}
	}
}

func checkIssueVendorOrder(t *testing.T, real bool, order string) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	low := createTask(t, p, "origin", "First issue")
	high := createTask(t, p, "origin", "Second issue")
	first, last := low.ID, high.ID
	if order != "newer-high-id" {
		first, last = high.ID, low.ID
	}
	claim := func(id int64, vendor string) {
		leaseClaim(t, p, workerCaller(), apicontract.IssueLockArgs{ID: id, Agent: "lane", Host: "node", Vendor: vendor})
	}
	claim(first, "gemini")
	if order != "same-time" {
		p.f.offset.Add(int64(time.Minute))
	}
	claim(last, "chatgpt")
	want := "chatgpt"
	if order == "same-time" {
		want = "gemini" // Higher issue ID wins a timestamp tie.
	}
	rows := map[int64]string{first: "gemini", last: "chatgpt"}
	// A newer claim outside the reader's scope must not compete.
	registerIssueUpstream(t, p, "private")
	hidden := createTask(t, p, "private", "Private claim")
	p.f.offset.Add(int64(time.Minute))
	if err := p.f.c.People.Issues.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, stateport.IssueLockRequest{ID: hidden.ID, Owner: "worker", Agent: "lane", Display: model.IssueLockDisplay{Host: "node", Vendor: "other"}}); err != nil {
		t.Fatal(err)
	}
	assertVendorReadsAgree(t, p, want, rows)
	leaseClaim(t, p, workerCaller(), apicontract.IssueLockArgs{ID: last, Agent: "lane", Host: "node", Release: true})
	assertVendorReadsAgree(t, p, "gemini", map[int64]string{first: "gemini"})
	p.f.offset.Add(int64(model.IssueLeaseDuration))
	call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{Workspace: true})
	page, err := execute(t.Context(), call, err)
	if err != nil || page.Agents == nil || page.Agents.Count != 0 || len(page.Agents.ByVendor) != 0 {
		t.Fatal("expired claims still counted", page.Agents, err)
	}
}

func assertVendorReadsAgree(t *testing.T, p *peopleFixture, want string, locks map[int64]string) {
	t.Helper()
	seen := map[string]int{}
	for i := range 40 {
		q := apicontract.IssueListArgs{Workspace: true}
		switch i % 3 {
		case 1:
			q.View = model.IssueViewInProgress
		case 2:
			q.Query = "unmatched"
		}
		call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), q)
		page, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		assertVendorAggregate(t, page.Agents, want, seen)
		assertVendorIssuePage(t, page, q, locks)
	}
	t.Logf("40 reads: want=%s, observed=%v", want, seen)
}

func assertVendorIssuePage(t *testing.T, page apicontract.IssuePage, q apicontract.IssueListArgs, locks map[int64]string) {
	t.Helper()
	wantRows := 2
	if q.View == model.IssueViewInProgress {
		wantRows = len(locks)
	} else if q.Query != "" {
		wantRows = 0
	}
	if len(page.Issues) != wantRows {
		t.Fatal("issue scope or filtering changed", page.Issues)
	}
	for j, issue := range page.Issues {
		if j > 0 && page.Issues[j-1].ListOrder().Compare(issue.ListOrder()) > 0 {
			t.Fatal("issue order changed", page.Issues)
		}
		if vendor, ok := locks[issue.ID]; ok && (issue.Lock == nil || issue.Lock.Vendor != vendor) {
			t.Fatal("per-issue declaration changed", issue)
		} else if !ok && issue.Lock != nil {
			t.Fatal("released claim still visible", issue)
		}
	}
}

func assertVendorAggregate(t *testing.T, agents *model.AgentsOnline, want string, seen map[string]int) {
	t.Helper()
	if agents == nil || agents.Count != 1 {
		t.Fatal("session deduplication changed", agents)
	}
	for vendor := range agents.ByVendor {
		seen[vendor]++
	}
	if !reflect.DeepEqual(agents.ByVendor, map[string]int{want: 1}) {
		t.Errorf("latest live claim must win: want=%s, agents=%+v", want, agents)
	}
}

func TestIssueVendorMCPRepeatedReads(t *testing.T) {
	pages := multiClaimVendorMCPPages(t)
	seen := map[string]int{}
	for _, page := range pages {
		assertVendorAggregate(t, page.Agents, "chatgpt", seen)
		if len(page.Issues) != 2 || page.Issues[0].Lock == nil || page.Issues[1].Lock == nil || page.Issues[0].Lock.Vendor != "chatgpt" || page.Issues[1].Lock.Vendor != "gemini" {
			t.Fatal("per-issue MCP declarations changed", page.Issues)
		}
	}
	t.Logf("40 MCP reads: %v", seen)
}

func multiClaimVendorMCPPages(t *testing.T) []apicontract.IssuePage {
	t.Helper()
	p := people(t)
	p.f.offset.Add(int64(8*time.Hour + 22*time.Minute))
	m := newLeaseMCP(t, p)
	first := createTask(t, p, "origin", "First vendor declaration")
	last := createTask(t, p, "origin", "Second vendor declaration")
	m.call("issue_lock", apicontract.IssueLockArgs{ID: first.ID, Agent: "lane", Host: "node", Vendor: "gemini"})
	p.f.offset.Add(int64(time.Second))
	m.call("issue_lock", apicontract.IssueLockArgs{ID: last.ID, Agent: "lane", Host: "node", Vendor: "chatgpt"})
	var pages []apicontract.IssuePage
	for range 40 {
		var page apicontract.IssuePage
		if err := json.Unmarshal(m.call("issue_list", apicontract.IssueListArgs{Workspace: true}), &page); err != nil {
			t.Fatal(err)
		}
		pages = append(pages, page)
	}
	return pages
}
