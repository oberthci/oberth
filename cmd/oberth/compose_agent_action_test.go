//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
)

func TestComposedPushClaimDoesNotBookAgent(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.enrollJoined(t)
	f.bindClient(t)
	var issue apicontract.IssueResult
	body := "Record the operation."
	if err := f.administratorClient(t).Invoke(t.Context(), "issue_create", apicontract.IssueCreateArgs{Title: "operation observation", Body: &body, Repo: gittest.Repository}, &issue); err != nil {
		t.Fatal(err)
	}
	if issue.Issue == nil {
		t.Fatal("missing issue")
	}
	ref := fmt.Sprintf("refs/heads/fix/%d-operation", issue.Issue.ID)
	if output, err := f.pushResult(t, ref, "-o", "oberth.agent=lane", "-o", "oberth.host=node"); err != nil {
		t.Fatalf("push: %v %s", err, output)
	}
	assertComposedPushClaim(t, f, issue.Issue.ID)
}

func assertComposedPushClaim(t *testing.T, f *composedFixture, id int64) {
	t.Helper()
	page := composedWorkspace(t, f)
	if page.Agents == nil || page.Agents.Count != 1 || len(page.Agents.Rows) != 1 || page.Agents.Rows[0].State != "gone" {
		t.Fatalf("roster: %+v", page)
	}
	if !pushClaimListed(page.Issues, id) {
		t.Fatalf("missing push claim for issue %d: %+v", id, page.Issues)
	}
}

func composedWorkspace(t *testing.T, f *composedFixture) apicontract.IssuePage {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), "GET", f.config.Public.URL+"/api/issues?workspace=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := f.client(f.config.Listen.HTTPS, f.adminCertificate).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reply.Body.Close() }()
	var page apicontract.IssuePage
	if err := json.NewDecoder(reply.Body).Decode(&page); err != nil || reply.StatusCode != http.StatusOK {
		t.Fatal("workspace", reply.StatusCode, err)
	}
	return page
}

func pushClaimListed(issues []model.Issue, id int64) bool {
	return slices.ContainsFunc(issues, func(issue model.Issue) bool {
		return issue.ID == id && issue.Lock != nil && issue.Lock.Agent == "lane" && issue.Lock.Host == "node"
	})
}
