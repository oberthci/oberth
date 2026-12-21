package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type pushRunIssuesProbe struct {
	service.IssueStore
	calls int
}

func (p *pushRunIssuesProbe) RunIssuesForRun(ctx context.Context, s stateport.IssueScope, b stateport.IssueBranch, id string) ([]model.Issue, bool, error) {
	p.calls++
	return p.IssueStore.RunIssuesForRun(ctx, s, b, id)
}

func TestPushRunReadDoesNotDiscoverIssues(t *testing.T) {
	p := people(t)
	p.f.seed(stepmodel.RunFailed)
	v := seedRunIssue(t, p, repository, "topic")
	probe := &pushRunIssuesProbe{IssueStore: p.state}
	p.f.c.People.Issues = probe
	p.f.restart(t)
	c := workerCaller()
	c.Actor.Scope = []string{":push", repository}
	c.CredentialID = "review"
	p.f.store.Actors[c.Actor.Fingerprint] = c.Actor
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(c))
	w := scopedHTTPRequest(server, "GET", "/api/runs/"+runID, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	params, _ := apicontract.WithClientMetadata(json.RawMessage(fmt.Sprintf(`{"uri":"run://%s"}`, runID)))
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "resources/read", Params: params}
	raw, _ := json.Marshal(wire)
	request := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(raw)))
	request.Header = wire.Headers()
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	resource := httptest.NewRecorder()
	server.Handler().ServeHTTP(resource, request)
	var reply struct {
		Result struct{ Contents []struct{ Text string } }
	}
	if err := json.Unmarshal(resource.Body.Bytes(), &reply); err != nil || resource.Code != 200 || len(reply.Result.Contents) != 1 {
		t.Fatal(resource.Code, resource.Body.String(), err)
	}
	for surface, body := range map[string]string{
		"HTTP":     w.Body.String(),
		"MCP":      scopeMCPBody(t, scopedMCPRequest(server, "run_get", fmt.Sprintf(`{"id":%q}`, runID))),
		"resource": reply.Result.Contents[0].Text,
	} {
		var got struct {
			Issues []apicontract.RunIssue `json:"issues"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Issues) != 0 || strings.Contains(body, v.Title) {
			t.Errorf("%s disclosed unclaimed issues: %+v", surface, got.Issues)
		}
	}
	if probe.calls != 0 {
		t.Errorf("push run reads added RunIssues reads: %d", probe.calls)
	}
}
