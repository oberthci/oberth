package service_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// A laptop can sleep past the lease during one command. Its next request goes on
// under the same label, and nothing is sent twice.
func TestCommandGoesOnAfterItsLeaseExpired(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	calls := 0
	counted := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Name") == "issue_create" {
			calls++
		}
		handler.ServeHTTP(w, r)
	})
	remote := commandClient(t, p, counted)
	var page apicontract.IssuePage
	if err := remote.Invoke(t.Context(), "issue_list", apicontract.IssueListArgs{}, &page); err != nil {
		t.Fatal(err)
	}
	before := commandRow(t, p)
	p.f.offset.Add(int64(stateport.AgentLeaseTTL + time.Minute))
	create := map[string]any{"upstream": "origin", "title": "After the sleep", "body": "Booked again."}
	var created struct{ ID int64 }
	if err := remote.Invoke(t.Context(), "issue_create", create, &created); err != nil || created.ID == 0 || calls != 1 {
		t.Fatalf("after the sleep: id %d, %d requests, %v", created.ID, calls, err)
	}
	after := commandRow(t, p)
	if before.ID == after.ID || before.Label != after.Label || after.Label.Agent != "worker-one" {
		t.Fatalf("booked again as %+v, before %+v", after, before)
	}
	remote.EndCommandLease(t.Context())
	if rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now()); len(rows) != 0 || err != nil {
		t.Fatal("the ended command left its row", len(rows), err)
	}
}

func commandClient(t *testing.T, p *peopleFixture, handler http.Handler) *client.Client {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "token")
	if err := client.WritePrivate(token, []byte("valid")); err != nil {
		t.Fatal(err)
	}
	env := func(name string) string { return map[string]string{"OBERTH_AGENT": "worker-one"}[name] }
	remote, err := client.New(client.Config{
		Options:   client.Options{URL: "https://127.0.0.1", TokenFile: token},
		Transport: bookingTransport{handler, false}, Now: p.f.c.Now, CommandLease: client.NewCommandLease(env),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	return remote
}

func commandRow(t *testing.T, p *peopleFixture) stateport.AgentLease {
	t.Helper()
	rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
	if err != nil || len(rows) != 1 || rows[0].Source != "cli" {
		t.Fatal("command rows", len(rows), err)
	}
	return rows[0].AgentLease
}

// The Status page shows this count: every agent with a live lease, each once.
func TestRosterCountsAnAgentOnceAcrossBridgeCommandsAndGit(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	count := func(step string, want int) {
		t.Helper()
		if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != want || len(page.Agents.Rows) != want {
			t.Fatalf("%s: %d agents, want %d: %+v", step, page.Agents.Count, want, page.Agents.Rows)
		}
	}
	local, err := client.LocalIssueSession("worker-one")
	if err != nil {
		t.Fatal(err)
	}
	book := func(source, agent string) {
		t.Helper()
		label := model.IssueSession{Agent: agent, Host: local.Host}
		lease := stateport.AgentLease{ID: source + agent, Key: source + agent, TokenDigest: source + agent, Source: source, Vendor: "other",
			Label: label.ForActor(bookingCaller().Actor.Identity), Scope: bookingCaller().Actor.Scope, Started: p.f.c.Now(),
			Action: model.AgentAction{Operation: source, At: p.f.c.Now()}}
		if ok, err := p.state.BookAgentLease(t.Context(), lease.Key, lease, ""); err != nil || !ok {
			t.Fatal(source, agent, ok, err)
		}
	}
	book("git", "worker-one")
	book("cli", "worker-one")
	count("commands without a bridge", 1)
	t.Setenv("OBERTH_AGENT", "worker-one")
	peer := startBookingBridge(t, handler, "openai", false)
	count("with the tools bridge", 1)
	book("cli", "worker-two")
	count("with another agent's command", 2)
	peer.close(t)
	count("after the bridge ended", 2)
}
