package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"k8s.io/utils/clock"
)

func TestComposedInterruptedCommandLeasesLeaveRoom(t *testing.T) {
	state := leaseFixtureStore(t)
	var blocking atomic.Bool
	blocking.Store(true)
	started := make(chan struct{})
	bindings := fake.Bindings()
	bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(ctx context.Context) (apicontract.RunRecord, error) {
		if blocking.Load() {
			select {
			case started <- struct{}{}:
			case <-ctx.Done():
			}
			<-ctx.Done()
		}
		return apicontract.RunRecord{}, ctx.Err()
	}}
	environment, _, server, auth := leaseFixtureAPI(t, state, bindings)
	binary := composeBinary(t)
	for range 200 {
		killBookedCommand(t, binary, environment, started)
	}
	blocking.Store(false)
	rows, err := state.LiveAgentLeases(t.Context(), clock.RealClock{}.Now())
	if err != nil || len(rows) != 1 || rows[0].Source != "cli" || rows[0].Action.Operation != "run_get" {
		t.Fatalf("interrupted commands: %d rows, %v", len(rows), err)
	}
	auth.Set(apicontract.Caller{Actor: actor.Actor{Identity: "operator", Kind: "operator", Admin: true}, CredentialID: "operator-credential"}, nil)
	command := leaseRunGet(t.Context(), binary, environment)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("person's command: %v: %s", err, output)
	}
	git := leaseFixtureGit(t, state, binary)
	git.Git(t, git.Work, "push", "oberth", "HEAD:refs/heads/lease-fixture")
	auth.Set(apicontract.Caller{Actor: actor.Actor{Identity: "new-agent", Kind: "agent"}, CredentialID: "new-agent-credential"}, nil)
	meta := apicontract.ClientMetadata()
	meta[apicontract.AgentBookingMeta] = json.RawMessage(`0`)
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"new-bridge-fixture"`)
	reply := leaseFixtureRPC(t, server, leaseFixtureCall{method: "server/discover", params: apicontract.MCPParams{Meta: meta}, token: apicontract.AgentLeaseRegister})
	if reply.status != http.StatusOK || reply.header.Get(apicontract.AgentLeaseHeader) == "" {
		t.Fatal("new tools bridge did not book", reply.status)
	}
}

func TestComposedCommandLeaseRefusesOldWorkAndAllowsRecovery(t *testing.T) {
	state := leaseFixtureStore(t)
	_, _, server, _ := leaseFixtureAPI(t, state, fake.Bindings())
	params := func(name string) any {
		return map[string]any{"name": name, "arguments": map[string]any{"run": strings.Repeat("a", 32)}, "_meta": apicontract.ClientMetadata()}
	}
	old := leaseFixtureRPC(t, server, leaseFixtureCall{method: "tools/call", params: params("run_get")})
	if old.status != http.StatusForbidden || !strings.Contains(old.body, "sh fetch-oberth --force") {
		t.Fatalf("old CLI refusal: HTTP %d: %s", old.status, old.body)
	}
	resource := map[string]any{"uri": "run://" + strings.Repeat("a", 32), "_meta": apicontract.ClientMetadata()}
	if read := leaseFixtureRPC(t, server, leaseFixtureCall{method: "resources/read", params: resource}); read.status != http.StatusForbidden || !strings.Contains(read.body, "needs an agent lease") {
		t.Fatalf("a run was read as a resource without a lease: HTTP %d: %s", read.status, read.body)
	}
	for _, name := range []string{"system_status", "access_revoke", "uplink_revoke"} {
		request := map[string]any{"name": name, "arguments": map[string]any{}, "_meta": apicontract.ClientMetadata()}
		reply := leaseFixtureRPC(t, server, leaseFixtureCall{method: "tools/call", params: request})
		if strings.Contains(reply.body, "needs an agent lease") {
			t.Fatalf("recovery tool %s reached the lease gate: %s", name, reply.body)
		}
	}
}

type leaseFixtureCall struct {
	method, token string
	params        any
}

type leaseFixtureReply struct {
	status int
	header http.Header
	body   string
}

func leaseFixtureRPC(t *testing.T, server *httptest.Server, call leaseFixtureCall) leaseFixtureReply {
	t.Helper()
	data, err := json.Marshal(call.params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"fixture"`), Method: call.method, Params: data}
	body, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/mcp", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = wire.Headers()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer valid")
	if call.token != "" {
		req.Header.Set(apicontract.AgentLeaseHeader, call.token)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return leaseFixtureReply{status: resp.StatusCode, header: resp.Header, body: string(content)}
}

func killBookedCommand(t *testing.T, binary string, environment []string, started <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := leaseRunGet(ctx, binary, environment)
	var output bytes.Buffer
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-started:
		if err := cmd.Process.Kill(); err != nil {
			t.Error(err)
		}
		<-done
	case err := <-done:
		t.Fatalf("command exited before booking: %v: %s", err, output.String())
	case <-ctx.Done():
		<-done
		t.Fatalf("command never booked: %v: %s", ctx.Err(), output.String())
	}
}

func leaseRunGet(ctx context.Context, binary string, environment []string) *exec.Cmd {
	command := exec.CommandContext(ctx, binary, "run", "get", strings.Repeat("a", 32), "--json")
	command.Env = environment
	return command
}
