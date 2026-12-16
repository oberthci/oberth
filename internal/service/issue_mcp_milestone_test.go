package service_test

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/stepmodel"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func milestoneHTTPCaller(admin bool) apicontract.Caller {
	c := workerCaller()
	if admin {
		c = adminCaller()
	}
	c.CredentialID = "test-credential"
	return c
}

func milestoneMCPResult(t *testing.T, server *api.Server, tool, args string) apicontract.IssueResult {
	t.Helper()
	var result apicontract.IssueResult
	body := scopeMCPBody(t, scopedMCPRequest(server, tool, args))
	if err := json.Unmarshal([]byte(body), &result); err != nil || result.Issue == nil {
		t.Fatal("MCP issue operation failed", tool, body, err)
	}
	return result
}

func assertMCPMilestoneLink(t *testing.T, issue model.Issue, parent int64) {
	t.Helper()
	if issue.Milestone == nil || *issue.Milestone != parent {
		t.Fatal("milestone link differs", issue.ID, issue.Milestone, parent)
	}
}

func readMCPMilestoneIssue(t *testing.T, server *api.Server, id int64) model.Issue {
	t.Helper()
	var got model.Issue
	body := scopeMCPBody(t, scopedMCPRequest(server, "issue_get", fmt.Sprintf(`{"id":%d}`, id)))
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.ID != id {
		t.Fatal("MCP issue read failed", body, err)
	}
	return got
}

func TestMCPMilestoneCreateAssignAndClear(t *testing.T) {
	p := people(t) // Durable SQLite store behind the real MCP adapter.
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	root := milestoneMCPResult(t, server, "issue_create", `{"title":"Release","body":"Plan","kind":"milestone","upstream":"origin","due":"2026-12-31"}`)
	if root.Issue.Kind != model.IssueMilestone || root.Issue.Due != "2026-12-31" {
		t.Fatal(root)
	}
	child := milestoneMCPResult(t, server, "issue_create", fmt.Sprintf(`{"title":"Component","body":"Plan","kind":"milestone","milestone":%d}`, root.ID))
	member := milestoneMCPResult(t, server, "issue_create", fmt.Sprintf(`{"title":"Task","body":"Work","milestone":%d}`, child.ID))
	if member.Issue.Kind != model.IssueManual {
		t.Fatal("omitted kind did not default to manual", member)
	}
	assertMCPMilestoneLink(t, *member.Issue, child.ID)
	assertMCPMilestoneLink(t, *child.Issue, root.ID)
	one := milestoneMCPResult(t, server, "issue_create", `{"title":"Unassigned","body":"Work"}`)
	assigned := milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"expected_revision":%d,"milestone":%d}`, one.ID, one.Issue.Revision, child.ID))
	assertMCPMilestoneLink(t, *assigned.Issue, child.ID)
	if assigned.Issue.Revision != one.Issue.Revision+1 {
		t.Fatal("assignment did not advance revision", assigned)
	}
	milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"due":"2027-01-31"}`, root.ID))
	milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"due":null}`, root.ID))
	milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"milestone":null}`, one.ID))
	if got := readMCPMilestoneIssue(t, server, root.ID); got.Due != "2027-01-31" {
		t.Fatal("null did not preserve due date", got)
	}
	assertMCPMilestoneLink(t, readMCPMilestoneIssue(t, server, one.ID), child.ID)
	cleared := milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"milestone":0}`, one.ID))
	dateCleared := milestoneMCPResult(t, server, "issue_update", fmt.Sprintf(`{"id":%d,"due":""}`, root.ID))
	if cleared.Issue.Milestone != nil || dateCleared.Issue.Due != "" {
		t.Fatal("clear did not persist", cleared, dateCleared)
	}
}

// The CLI sends its typed flag input through this same client.Call path.
// Compare its public refusals with direct MCP JSON, using the real service/store.
func milestoneCLIClient(t *testing.T, p *peopleFixture, server *api.Server) *client.Client {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "bearer")
	if err := client.WritePrivate(token, []byte("valid")); err != nil {
		t.Fatal(err)
	}
	remote, err := client.New(client.Config{Now: p.f.c.Now, Options: client.Options{URL: "https://ci.example/mcp", TokenFile: token}, Transport: reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w.Result(), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	return remote
}

type milestoneRefusalCase struct {
	name, tool, raw, reason string
}

func milestoneRefusalArgs(t *testing.T, test milestoneRefusalCase, id int64) string {
	t.Helper()
	var input map[string]any
	if err := json.Unmarshal([]byte(test.raw), &input); err != nil {
		t.Fatal(err)
	}
	if test.tool == "issue_create" {
		input["title"], input["body"] = "Refused", "Work"
	} else {
		input["id"] = id
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func milestoneCLIInput(t *testing.T, test milestoneRefusalCase) any {
	t.Helper()
	if test.tool == "issue_create" {
		var q apicontract.IssueCreateArgs
		if err := json.Unmarshal([]byte(test.raw), &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	if test.name == "kind is immutable" {
		return json.RawMessage(test.raw) // CLI raw tool input preserves unknown fields.
	}
	var q apicontract.IssueUpdateArgs
	if err := json.Unmarshal([]byte(test.raw), &q); err != nil {
		t.Fatal(err)
	}
	return q
}

func assertMCPMilestoneRefusal(t *testing.T, server *api.Server, remote *client.Client, test milestoneRefusalCase) {
	t.Helper()
	var direct struct {
		Code           publicerr.Code
		Reason, Detail string
		Remedy         stepmodel.NextStep
	}
	body := scopeMCPBody(t, scopedMCPRequest(server, test.tool, test.raw))
	if err := json.Unmarshal([]byte(body), &direct); err != nil || direct.Code != publicerr.InvalidInput || direct.Reason != test.reason {
		t.Fatal("unexpected direct MCP refusal", body, err)
	}
	err := remote.Invoke(t.Context(), test.tool, milestoneCLIInput(t, test), nil)
	if err == nil {
		t.Fatal("CLI client accepted refused input")
	}
	cli := publicerr.Classify(err)
	if cli.Code() != direct.Code || cli.Reason() != direct.Reason || cli.Remedy() != direct.Remedy.Message || cli.Detail != direct.Detail {
		t.Fatal("CLI/MCP refusal differs", cli, body)
	}
}

func TestMCPMilestoneRefusalsMatchCLIClient(t *testing.T) {
	p := people(t)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	remote := milestoneCLIClient(t, p, server)
	root := milestoneMCPResult(t, server, "issue_create", `{"title":"Release","body":"Plan","kind":"milestone"}`)
	one := milestoneMCPResult(t, server, "issue_create", `{"title":"Task","body":"Work"}`)
	for _, test := range []milestoneRefusalCase{
		{"unknown kind", "issue_create", `{"kind":"unknown"}`, "Invalid field: kind."},
		{"CI kind", "issue_create", `{"kind":"ci"}`, "Invalid field: kind."},
		{"create negative milestone", "issue_create", `{"milestone":-1}`, "Invalid request argument: milestone."},
		{"update negative milestone", "issue_update", `{"milestone":-1}`, "Invalid request argument: milestone."},
		{"create invalid date", "issue_create", `{"kind":"milestone","due":"2026-02-29"}`, "invalid due date"},
		{"update invalid date", "issue_update", `{"due":"tomorrow"}`, "invalid due date"},
		{"create manual due", "issue_create", `{"due":"2026-12-31"}`, "due requires a milestone"},
		{"update manual due", "issue_update", `{"due":"2026-12-31"}`, "due requires a milestone"},
		{"create nonmilestone target", "issue_create", fmt.Sprintf(`{"milestone":%d}`, one.ID), "target is not a milestone"},
		{"update nonmilestone target", "issue_update", fmt.Sprintf(`{"milestone":%d}`, one.ID), "target is not a milestone"},
		{"kind is immutable", "issue_update", `{"kind":"manual"}`, "A JSON field is unknown."},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := root.ID
			if test.name == "update manual due" {
				id = one.ID
			}
			test.raw = milestoneRefusalArgs(t, test, id)
			assertMCPMilestoneRefusal(t, server, remote, test)
		})
	}
	for _, before := range []model.Issue{*root.Issue, *one.Issue} {
		got, err := p.state.Issue(t.Context(), before.ID)
		if err != nil || !reflect.DeepEqual(got, before) {
			t.Fatal("refusal changed durable issue", before.ID, err)
		}
	}
}

func TestMCPMilestoneAuthorizationUnchanged(t *testing.T) {
	p := people(t)
	registerIssueUpstream(t, p, "other")
	auth := apifake.NewAuth(milestoneHTTPCaller(true))
	server := serviceHTTPServer(t, p.f, auth)
	global := milestoneMCPResult(t, server, "issue_create", `{"title":"Global","body":"Plan","kind":"milestone","upstream":"global"}`)
	hidden := milestoneMCPResult(t, server, "issue_create", `{"title":"Hidden","body":"Plan","kind":"milestone","upstream":"other"}`)
	one := milestoneMCPResult(t, server, "issue_create", `{"title":"Task","body":"Work","upstream":"origin"}`)
	auth.Set(milestoneHTTPCaller(false), nil)
	for _, test := range []struct {
		tool, raw string
		code      publicerr.Code
	}{
		{"issue_create", `{"title":"Global","body":"Plan","kind":"milestone","upstream":"global"}`, publicerr.Forbidden},
		{"issue_create", fmt.Sprintf(`{"title":"Task","body":"Work","upstream":"origin","milestone":%d}`, hidden.ID), publicerr.NotFound},
		{"issue_update", fmt.Sprintf(`{"id":%d,"milestone":%d}`, one.ID, hidden.ID), publicerr.NotFound},
		{"issue_update", fmt.Sprintf(`{"id":%d,"milestone":%d}`, one.ID, global.ID), publicerr.NotFound},
		{"issue_update", fmt.Sprintf(`{"id":%d,"due":"2026-12-31"}`, hidden.ID), publicerr.NotFound},
	} {
		body := scopeMCPBody(t, scopedMCPRequest(server, test.tool, test.raw))
		var refusal struct{ Code publicerr.Code }
		if err := json.Unmarshal([]byte(body), &refusal); err != nil || refusal.Code != test.code {
			t.Fatal("MCP scope changed", test.tool, body, err)
		}
	}
	got, err := p.state.Issue(t.Context(), one.ID)
	if err != nil || got.Milestone != nil || got.Revision != one.Issue.Revision {
		t.Fatal("refused link changed issue", got, err)
	}
}
