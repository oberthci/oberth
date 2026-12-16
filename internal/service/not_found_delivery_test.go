package service_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestNotFoundDeliveryDoesNotRevealExistence(t *testing.T) {
	t.Parallel()
	// Cases stay serial: each reply is compared with the preceding case.
	const id = "abcdef02000000000000000000000002"
	replies := map[string]string{}
	for _, location := range []string{"absent", "other installation", "other repository", "other tenant"} {
		t.Run(location, func(t *testing.T) {
			p, who := repositoryScopeFixture(t)
			seedNotFoundLocation(t, p, location, id)
			server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
			for _, query := range []struct{ tool, args, path string }{
				{"run_get", `{"id":"` + id + `"}`, "/api/runs/" + id},
				{"run_hold_list", `{"id":"` + id + `"}`, ""},
				{"run_hold_exec", `{"id":"` + id + `","step":"build","argv":["pwd"]}`, ""},
				{"run_hold_release", `{"id":"` + id + `","step":"build","category":"outside-container"}`, ""},
				{"run_cancel", `{"id":"` + id + `"}`, ""},
				{"run_rerun", `{"id":"` + id + `"}`, ""},
				{"run_logs", `{"id":"` + id + `"}`, "/api/runs/" + id + "/logs"},
				{"run_wait", `{"id":"` + id + `","until":"finished"}`, ""},
				{"issue_get", `{"id":1}`, "/api/issues/1"},
				{"issue_get_many", `{"ids":[1]}`, ""},
				{"issue_append", `{"id":1,"text":"edit"}`, ""},
				{"issue_update", `{"id":1}`, ""},
				{"issue_lock", `{"id":1}`, ""},
				{"issue_close", `{"id":1}`, ""},
				{"issue_delete", `{"id":1}`, ""},
			} {
				bodies := map[string]string{"MCP": notFoundMCPBody(t, server, query.tool, query.args)}
				if query.path != "" {
					response := scopedHTTPRequest(server, "GET", query.path, "")
					if response.Code != 404 {
						t.Fatal(response.Code, response.Body.String())
					}
					bodies["HTTP"] = response.Body.String()
				}
				for transport, body := range bodies {
					key := fmt.Sprintf("%s/%s", query.tool, transport)
					assertNotFoundDelivery(t, body, replies[key])
					replies[key] = body
				}
			}
		})
	}
}

func assertNotFoundDelivery(t *testing.T, body, previous string) {
	t.Helper()
	var problem struct {
		Code           publicerr.Code
		Reason, Detail string
	}
	if err := json.Unmarshal([]byte(body), &problem); err != nil {
		t.Fatal(err)
	}
	if problem.Code != publicerr.NotFound || publicerr.CheckMessage(problem.Reason, 40) != nil || problem.Detail != "Server: \"http://example.com\"\nIdentity: \"sandbox\"" {
		t.Fatalf("missing bounded lookup diagnostics: %s", body)
	}
	if previous != "" && previous != body {
		t.Fatalf("existence changed reply: %s\n%s", previous, body)
	}
	for _, secret := range []string{neighboringRepository, "private/other/widget", "private title", "abcdef02000000000000000000000002", "fingerprint", "test-credential"} {
		if strings.Contains(body, secret) {
			t.Fatalf("lookup leaked %q: %s", secret, body)
		}
	}
}

func seedNotFoundLocation(t *testing.T, p *peopleFixture, location, id string) {
	t.Helper()
	if location != "absent" {
		target := p
		if location == "other installation" {
			target, _ = repositoryScopeFixture(t)
		}
		repo := neighboringRepository
		if location == "other tenant" {
			repo = "private/other/widget"
			if err := target.state.RegisterUpstream(t.Context(), stateport.Action{Actor: "owner"}, stateport.Upstream{Name: "private", Org: "other", Kind: "git", BaseURL: "https://private.oberth.ci", KeyName: "source"}); err != nil {
				t.Fatal(err)
			}
			if _, err := target.state.RegisterRepository(t.Context(), stateport.Action{Actor: "owner"}, repo); err != nil {
				t.Fatal(err)
			}
		}
		seedRepositoryScopeRun(t, target, repo, id)
		target.f.holds.setLive(id, []model.LiveHold{fixtureHold(id)})
		issue, err := target.state.CreateIssue(t.Context(), stateport.Action{Actor: "owner"}, model.Issue{Upstream: strings.Split(repo, "/")[0], Repo: repo, Kind: model.IssueManual, Title: "private title"})
		if err != nil || issue.ID != 1 {
			t.Fatal(issue.ID, err)
		}
	}
}

func notFoundMCPBody(t *testing.T, server *api.Server, tool, args string) string {
	t.Helper()
	body := scopeMCPBody(t, scopedMCPRequest(server, tool, args))
	if tool != "issue_get_many" {
		return body
	}
	var batch struct {
		Issues []struct {
			ID    int64
			Error json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(body), &batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Issues) != 1 || batch.Issues[0].ID != 1 || len(batch.Issues[0].Error) == 0 {
		t.Fatal(body)
	}
	return string(batch.Issues[0].Error)
}
