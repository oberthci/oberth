//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
)

func TestComposedPushRecordsAgentLastAction(t *testing.T) {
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
	row := composedAgentActionRow(t, f)

	if row.Agent != "lane" || row.Host != "node" || row.State != "gone" || row.LastAction == nil || row.LastAction.Operation != "git push" || row.LastAction.At.IsZero() {
		t.Fatalf("push action: %+v", row)
	}
	if len(row.Issues) != 1 || row.Issues[0] != issue.Issue.ID {
		t.Fatalf("push claim: %+v", row)
	}
}

func composedAgentActionRow(t *testing.T, f *composedFixture) model.OnlineAgent {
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
	if err := json.NewDecoder(reply.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if reply.StatusCode != 200 || page.Agents == nil || len(page.Agents.Rows) != 1 {
		t.Fatalf("roster: %d %+v", reply.StatusCode, page)
	}
	return page.Agents.Rows[0]
}
