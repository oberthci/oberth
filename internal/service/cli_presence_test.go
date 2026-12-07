package service_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

type presenceRoundTrip func(*http.Request) (*http.Response, error)

func (f presenceRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCLIAndMCPAgentsShareIssuePresenceAndExpiry(t *testing.T) {
	p := people(t)
	now := p.f.c.Now()
	p.f.c.Now = func() time.Time { return now }
	p.f.restart(t)
	first, second := evidenceIssue(t, p, repository), evidenceIssue(t, p, repository)
	cli := workerCaller()
	cli.Actor.Kind = "agent"
	cli.CredentialID = "cli-credential"
	mcp := cli
	mcp.Actor.Identity, mcp.Actor.Fingerprint, mcp.CredentialID = "second-worker", "second-key", "mcp-credential"
	p.f.store.Actors[mcp.Actor.Fingerprint] = mcp.Actor
	auth := apifake.NewAuth(cli)
	registry, err := api.Builtin(p.f.s.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	runtime := apifake.NewClock().Runtime()
	runtime.Now = p.f.c.Now
	server, err := api.New(api.Config{Auth: auth, Registry: registry, Views: p.f.s.Views(), Runtime: runtime, Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	c, err := client.New(client.Config{Options: client.Options{URL: "https://example.test"}, Now: p.f.c.Now, Transport: presenceRoundTrip(func(r *http.Request) (*http.Response, error) {
		auth.Set(cli, nil)
		r.Header.Set("Authorization", "Bearer valid")
		r.RemoteAddr = "192.0.2.1:50000"
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w.Result(), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	active := "active"
	var lock model.IssueLock
	if err := c.Invoke(t.Context(), "issue_lock", apicontract.IssueLockArgs{ID: first.ID}, &lock); err != nil {
		t.Fatal(err)
	}
	if err := c.Invoke(t.Context(), "issue_update", apicontract.IssueUpdateArgs{ID: first.ID, ExpectedRevision: &first.Revision, WorkStatus: &active}, nil); err != nil {
		t.Fatal(err)
	}
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientInfoMeta] = json.RawMessage(`{"name":"Claude Code","version":"1"}`)
	meta[apicontract.ClientHostMeta] = json.RawMessage(`"builder"`)
	params, _ := json.Marshal(map[string]any{"name": "issue_lock", "arguments": apicontract.IssueLockArgs{ID: second.ID, Host: "builder"}, "_meta": meta})
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params}
	raw, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	r.Header = wire.Headers()
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = "192.0.2.2:50000"
	auth.Set(mcp, nil)
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	read := func(path string, out any) {
		t.Helper()
		owner := adminCaller()
		owner.CredentialID = "owner-credential"
		auth.Set(owner, nil)
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer valid")
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	var page apicontract.IssuePage
	read("/api/issues", &page)
	if page.Agents == nil || page.Agents.Count != 2 || page.Agents.ByVendor["other"] != 1 || page.Agents.ByVendor["claude"] != 1 {
		t.Fatalf("agents: %+v", page.Agents)
	}
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	host = host[:min(len(host), 40)]
	for _, want := range []struct {
		id                  int64
		owner, host, vendor string
	}{{first.ID, cli.Actor.Identity, host, "other"}, {second.ID, mcp.Actor.Identity, "builder", "claude"}} {
		var issue model.Issue
		read("/api/issues/"+strconv.FormatInt(want.id, 10)+"?activity=24h", &issue)
		if issue.Lock == nil || issue.Lock.Owner != want.owner || issue.Lock.Host != want.host || issue.Lock.Vendor != want.vendor {
			t.Fatalf("AGENT display: %+v", issue.Lock)
		}
		if len(issue.Activity) != 1 || issue.Activity[0].Actor != want.owner || issue.Activity[0].Status != "online" || issue.Activity[0].Kind != "mcp" {
			t.Fatalf("activity: %+v", issue.Activity)
		}
	}
	now = now.Add(2 * time.Minute)
	read("/api/issues", &page)
	if page.Agents.Count != 0 {
		t.Fatal("expired agents online", page.Agents)
	}
	var issue model.Issue
	read("/api/issues/"+strconv.FormatInt(first.ID, 10)+"?activity=24h", &issue)
	if len(issue.Activity) != 1 || issue.Activity[0].Status != "offline" || issue.Activity[0].Calls != 2 {
		t.Fatalf("expired CLI: %+v", issue.Activity)
	}
	now = now.Add(24*time.Hour - 2*time.Minute)
	issue = model.Issue{}
	read("/api/issues/"+strconv.FormatInt(first.ID, 10)+"?activity=24h", &issue)
	if len(issue.Activity) != 0 {
		t.Fatal("retained expired presence", issue.Activity)
	}
}
