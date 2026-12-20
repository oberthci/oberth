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
	environment, _, server := leaseFixtureAPI(t, state, bindings)
	binary := composeBinary(t)
	for i := range 200 {
		killBookedCommand(t, binary, environment, started, i)
	}
	blocking.Store(false)
	rows, err := state.LiveAgentLeases(t.Context(), clock.RealClock{}.Now())
	if err != nil || len(rows) != 1 || rows[0].Source != "cli" || rows[0].Action.Operation != "run_get" {
		t.Fatalf("interrupted commands: %d rows, %v", len(rows), err)
	}
	command := leaseRunGet(t.Context(), binary, environment)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("person's command: %v: %s", err, output)
	}
	git := leaseFixtureGit(t, state, binary)
	git.Git(t, git.Work, "push", "oberth", "HEAD:refs/heads/lease-fixture")
	meta := apicontract.ClientMetadata()
	meta[apicontract.AgentBookingMeta] = json.RawMessage(`0`)
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"new-bridge-fixture"`)
	reply, _ := leaseFixtureRPC(t, server, "server/discover", apicontract.MCPParams{Meta: meta}, http.Header{apicontract.AgentLeaseHeader: []string{apicontract.AgentLeaseRegister}})
	if reply.StatusCode != http.StatusOK || reply.Header.Get(apicontract.AgentLeaseHeader) == "" {
		t.Fatal("new tools bridge did not book", reply.StatusCode)
	}
}

func TestComposedCommandLeaseRefusesOldWorkAndAllowsRecovery(t *testing.T) {
	state := leaseFixtureStore(t)
	_, _, server := leaseFixtureAPI(t, state, fake.Bindings())
	params := func(name string) any {
		return map[string]any{"name": name, "arguments": map[string]any{"run": strings.Repeat("a", 32)}, "_meta": apicontract.ClientMetadata()}
	}
	old, message := leaseFixtureRPC(t, server, "tools/call", params("run_get"), nil)
	if old.StatusCode != http.StatusForbidden || !strings.Contains(message, "sh fetch-oberth --force") {
		t.Fatalf("old CLI refusal: HTTP %d: %s", old.StatusCode, message)
	}
	for _, name := range []string{"system_status", "access_revoke", "uplink_revoke"} {
		request := map[string]any{"name": name, "arguments": map[string]any{}, "_meta": apicontract.ClientMetadata()}
		_, message = leaseFixtureRPC(t, server, "tools/call", request, nil)
		if strings.Contains(message, "needs an agent lease") {
			t.Fatalf("recovery tool %s reached the lease gate: %s", name, message)
		}
	}
}

func leaseFixtureRPC(t *testing.T, server *httptest.Server, method string, params any, extra http.Header) (*http.Response, string) {
	t.Helper()
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"fixture"`), Method: method, Params: data}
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
	for k, v := range extra {
		req.Header[k] = v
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
	return resp, string(content)
}

func killBookedCommand(t *testing.T, binary string, environment []string, started <-chan struct{}, iteration int) {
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
		t.Fatalf("command %d exited before booking: %v: %s", iteration, err, output.String())
	case <-ctx.Done():
		<-done
		t.Fatalf("command %d never booked: %v: %s", iteration, ctx.Err(), output.String())
	}
}

func leaseRunGet(ctx context.Context, binary string, environment []string) *exec.Cmd {
	command := exec.CommandContext(ctx, binary, "run", "get", strings.Repeat("a", 32), "--json")
	command.Env = environment
	return command
}
