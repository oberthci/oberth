package service_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const neighboringRepository = "origin/team/product"

// A real enrollment, credential lookup, catalogue, run store and issue store
// feed the production REST and MCP adapters.
func repositoryScopeFixture(t *testing.T) (*peopleFixture, apicontract.Caller) {
	t.Helper()
	p := people(t)
	if _, err := p.state.RegisterRepository(t.Context(), stateport.Action{Actor: "owner"}, neighboringRepository); err != nil {
		t.Fatal(err)
	}
	p.f.c.Catalog, p.f.c.Runs, p.f.c.Events = p.state, p.state, p.state
	p.f.restart(t)
	csr, key := publicKeys(t)
	digest := apicontract.SecretDigest("repository-scope-test")
	call, err := p.f.s.PrepareUplinkAdd(t.Context(), adminCaller(), apicontract.UplinkAddArgs{Identity: "sandbox", Scope: []string{repository}, SshPublicKey: key, CSR: csr, BearerDigest: digest})
	result, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("repository enrollment refused", err)
	}
	who, err := p.state.Authenticate(t.Context(), 0, digest)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := clientcert.ParseCertificate([]byte(result.Certificate))
	if err != nil {
		t.Fatal(err)
	}
	cert, err := p.state.AuthenticateCertificate(t.Context(), 0, base64.StdEncoding.EncodeToString(leaf.RawSubjectPublicKeyInfo))
	if err != nil || !slices.Equal(cert.Scope, who.Scope) || !cert.CanTouchRepository(repository) || cert.CanTouchRepository(neighboringRepository) {
		t.Fatal("certificate widened repository scope", cert, err)
	}
	p.f.store.Actors[who.Fingerprint] = who
	return p, apicontract.Caller{Actor: who, CredentialID: "test-credential"}
}

func seedRepositoryScopeRun(t *testing.T, p *peopleFixture, repo, id string) {
	t.Helper()
	b := batch(t)
	b.Repository, b.ReceiveID = repo, id
	r := &b.Runs[0]
	r.Request.Repo, r.Request.ReceiveID = repo, id
	r.Prepared = landedAdmission(t, id, r.Request)
	r.Events[0].Event.Repo, r.Events[0].Event.RunID, r.Events[0].Dedupe = repo, id, id
	if _, err := p.state.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
}

func scopedHTTPRequest(server *api.Server, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	return w
}

func scopedMCPRequest(server *api.Server, tool, args string) *httptest.ResponseRecorder {
	params, _ := apicontract.WithClientMetadata(json.RawMessage(`{"name":"` + tool + `","arguments":` + args + `}`))
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params}
	body, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(body)))
	r.Header = wire.Headers()
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	return w
}

func TestRepositoryScopeRESTAndMCP(t *testing.T) {
	p, who := repositoryScopeFixture(t)
	own, hidden := runID, "abcdef02000000000000000000000002"
	seedRepositoryScopeRun(t, p, repository, own)
	seedRepositoryScopeRun(t, p, neighboringRepository, hidden)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	assertRepositoryScopeRefusals(t, p, server, hidden)
	for _, path := range []string{"/api/runs", "/api/runs?upstreams=origin", "/api/repos", "/api/runs/" + own} {
		response := scopedHTTPRequest(server, "GET", path, "")
		body := response.Body.String()
		if response.Code != 200 || !strings.Contains(body, repository) || strings.Contains(body, neighboringRepository) || strings.Contains(body, hidden) {
			t.Fatalf("repository list/get scope: %s: %d %s", path, response.Code, body)
		}
	}
	response := scopedMCPRequest(server, "run_get", `{"id":"`+own+`"}`)
	if strings.Contains(scopeMCPBody(t, response), `"code":`) || !strings.Contains(scopeMCPBody(t, response), own) {
		t.Fatal("own repository MCP refused", scopeMCPBody(t, response))
	}
}

func TestRepositoryScopeIssuesAndEvents(t *testing.T) {
	p, who := repositoryScopeFixture(t)
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	own := seedRepositoryScopeIssues(t, p, server)
	for _, query := range []string{"", "?upstreams=origin", "?upstreams=*"} {
		response := scopedHTTPRequest(server, "GET", "/api/issues"+query, "")
		body := response.Body.String()
		if response.Code != 200 || !strings.Contains(body, `"total":1`) || !strings.Contains(body, repository) || strings.Contains(body, neighboringRepository) {
			t.Fatal("issue counts or page leaked scope", body)
		}
	}
	response := scopedHTTPRequest(server, "GET", fmt.Sprintf("/api/issues/%d", own), "")
	if response.Code != 200 {
		t.Fatal("own issue refused", response.Body.String())
	}
	response = scopedHTTPRequest(server, "POST", "/api/events/wait", `{"after_id":0,"kinds":["issue.updated"],"timeout_s":1}`)
	body := response.Body.String()
	if strings.Contains(body, `"code":`) || !strings.Contains(body, repository) || strings.Contains(body, neighboringRepository) || strings.Count(body, `"issue_id":`) != 1 {
		t.Fatal("issue events escaped repository scope", body)
	}
	response = scopedMCPRequest(server, "issue_create", `{"title":"task","body":"body"}`)
	if !strings.Contains(scopeMCPBody(t, response), `"code":`) {
		t.Fatal("repository identity created upstream-wide issue", scopeMCPBody(t, response))
	}
}

func TestRepositoryScopeRegistrationRejectsUnknownRepository(t *testing.T) {
	p := people(t)
	for _, name := range []string{"origin/team/absent", "origin/team/*", "origin/team", "origin/team/widget.git", "origin/team/widget/extra"} {
		csr, key := publicKeys(t)
		call, err := p.f.s.PrepareUplinkAdd(t.Context(), adminCaller(), apicontract.UplinkAddArgs{Identity: "unknown", Scope: []string{name}, SshPublicKey: key, CSR: csr})
		if _, err = execute(t.Context(), call, err); err == nil {
			t.Fatal("unknown repository issued authority", name)
		}
	}
	keys, err := p.state.IdentityKeys(t.Context(), "unknown")
	if err != nil || len(keys) != 0 || len(p.issuer.Identities) != 0 {
		t.Fatal("refused repository scope changed authority", keys, err)
	}
}

func TestRepositoryScopeChangeKeepsExactGrant(t *testing.T) {
	p, who := repositoryScopeFixture(t)
	names := []*string{new(neighboringRepository)}
	call, err := p.f.s.PrepareUplinkScope(t.Context(), adminCaller(), apicontract.UplinkScopeArgs{Identity: who.Actor.Identity, Scope: &names})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	key, err := p.state.Key(t.Context(), who.Actor.Fingerprint)
	if err != nil || !slices.Equal(key.Scope, []string{neighboringRepository}) {
		t.Fatal("scope change widened authority", key.Scope, err)
	}
	current := actor.Actor{Identity: key.Identity, AuthMethod: "ssh", Scope: key.Scope}
	if current.CanTouchRepository(repository) || !current.CanTouchRepository(neighboringRepository) {
		t.Fatal("scope change did not replace repository grant")
	}
}

func scopeMCPBody(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var wire struct {
		Result struct{ Content []struct{ Text string } }
	}
	if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) != 1 {
		t.Fatal("invalid MCP result", response.Body.String(), err)
	}
	return wire.Result.Content[0].Text
}

func TestRepositoryScopeInvitationRedemption(t *testing.T) {
	p := people(t)
	p.f.c.Catalog = p.state
	p.f.restart(t)
	secret := strings.Repeat("s", 48)
	call, err := p.f.s.PrepareUplinkInvite(t.Context(), adminCaller(), apicontract.UplinkInviteArgs{Identity: "invited-repo", Scope: []string{repository}, ServerURL: "https://ci.example/mcp", SecretDigest: digestText(secret)})
	invitation, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("repository invitation refused", err)
	}
	csr, key := publicKeys(t)
	got, err := p.f.s.Redeem(t.Context(), invitation.ID, model.InviteRedemption{Secret: secret, ServerURL: invitation.ServerURL, CAPin: invitation.CAPin, CSR: csr, SSHPublicKey: key})
	if err != nil || !slices.Equal(got.Scope, []string{repository}) {
		t.Fatal("redemption widened repository grant", got.Scope, err)
	}
	stored, err := p.state.Key(t.Context(), got.SSHFingerprint)
	if err != nil || !slices.Equal(stored.Scope, got.Scope) {
		t.Fatal("redemption persisted different scope", err)
	}
	call, err = p.f.s.PrepareUplinkInvite(t.Context(), adminCaller(), apicontract.UplinkInviteArgs{Identity: "absent-repo", Scope: []string{"origin/team/absent"}, ServerURL: "https://ci.example/mcp", SecretDigest: digestText(secret)})
	if _, err = execute(t.Context(), call, err); err == nil {
		t.Fatal("invited unregistered repository")
	}
}

func TestRepositoryScopeIssueReadsRefreshAuthority(t *testing.T) {
	p, who := repositoryScopeFixture(t)
	var ids []int64
	for _, repo := range []string{repository, neighboringRepository} {
		v, err := p.state.CreateIssue(t.Context(), stateport.Action{Actor: "owner"}, model.Issue{Upstream: "origin", Repo: repo, Kind: model.IssueManual, Title: "task"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, v.ID)
	}
	broad := who.Actor.Clone()
	broad.Scope = []string{"origin"}
	p.f.store.Actors[who.Actor.Fingerprint] = broad
	get, err := p.f.s.PrepareIssueGet(t.Context(), who, apicontract.IssueGetArgs{ID: ids[1]})
	if err != nil {
		t.Fatal(err)
	}
	list, err := p.f.s.PrepareIssueList(t.Context(), who, apicontract.IssueListArgs{})
	if err != nil {
		t.Fatal(err)
	}
	p.f.store.Actors[who.Actor.Fingerprint] = who.Actor
	if _, err := get(t.Context()); err == nil {
		t.Fatal("prepared issue read retained wider authority")
	}
	page, err := list(t.Context())
	if err != nil || len(page.Issues) != 1 || page.Issues[0].ID != ids[0] || page.Total != 1 {
		t.Fatal("prepared issue page retained wider authority", page, err)
	}
}

func seedRepositoryScopeIssues(t *testing.T, p *peopleFixture, server *api.Server) int64 {
	t.Helper()
	var own int64
	for _, repo := range []string{repository, neighboringRepository, "", "origin/team/widget-more"} {
		v, err := p.state.CreateIssue(t.Context(), stateport.Action{Actor: "owner", Events: []stateport.EventWrite{{Event: model.AgentEvent{Kind: string(model.EventIssueUpdated)}, Dedupe: "scope:" + repo}}}, model.Issue{Upstream: "origin", Repo: repo, Kind: model.IssueManual, Title: "task", Body: "private body"})
		if err != nil {
			t.Fatal(err)
		}
		if repo == repository {
			own = v.ID
			continue
		}
		assertHiddenRepositoryIssue(t, server, v.ID)
	}
	return own
}

func assertHiddenRepositoryIssue(t *testing.T, server *api.Server, id int64) {
	t.Helper()
	response := scopedHTTPRequest(server, "GET", fmt.Sprintf("/api/issues/%d", id), "")
	if response.Code != 404 {
		t.Fatal("outside repository issue exposed", id, response.Code, response.Body.String())
	}
	for _, tool := range []string{"issue_get", "issue_update", "issue_delete", "issue_append", "issue_lock", "issue_close"} {
		args := fmt.Sprintf(`{"id":%d}`, id)
		if tool == "issue_append" {
			args = fmt.Sprintf(`{"id":%d,"text":"edit"}`, id)
		}
		response = scopedMCPRequest(server, tool, args)
		if !strings.Contains(scopeMCPBody(t, response), `"code":"not_found"`) {
			t.Fatal("outside repository issue MCP accepted", tool, scopeMCPBody(t, response))
		}
	}
}

func assertRepositoryScopeRefusals(t *testing.T, p *peopleFixture, server *api.Server, hidden string) {
	t.Helper()
	_, before, err := p.state.Audit(t.Context(), 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/runs/" + hidden, "/api/runs/" + hidden + "/logs?step=build", "/api/runs/" + hidden + "/containers", "/api/runs?repo=" + neighboringRepository, "/api/repos?repo=" + neighboringRepository} {
		response := scopedHTTPRequest(server, "GET", path, "")
		if response.Code != 404 {
			t.Fatalf("outside repository read accepted: %s: %d %s", path, response.Code, response.Body.String())
		}
	}
	for _, tool := range []struct{ name, args string }{
		{"run_get", `{"id":"` + hidden + `"}`}, {"run_logs", `{"id":"` + hidden + `"}`},
		{"run_cancel", `{"id":"` + hidden + `"}`}, {"run_rerun", `{"id":"` + hidden + `"}`},
		{"run_list", `{"repo":"` + neighboringRepository + `"}`}, {"repo_list", `{"repo":"` + neighboringRepository + `"}`},
		{"logs", `{"sha":"` + head + `","repo":"` + neighboringRepository + `"}`},
		{"status", `{"ref":"topic","repo":"` + neighboringRepository + `"}`},
	} {
		response := scopedMCPRequest(server, tool.name, tool.args)
		if !strings.Contains(scopeMCPBody(t, response), `"code":"not_found"`) {
			t.Fatal("outside repository MCP accepted", tool.name, scopeMCPBody(t, response))
		}
	}
	_, after, err := p.state.Audit(t.Context(), 0, 1)
	if err != nil || before != after {
		t.Fatal("refused repository access changed audit", before, after, err)
	}
}
