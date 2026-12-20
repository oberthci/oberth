package api_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testdb"
	"k8s.io/utils/clock"
)

const recordedHostMetadata = `{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"example-host","version":"2.1.352"},"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}}}`

func previousReleaseClient(t *testing.T, ctx context.Context) string {
	t.Helper()
	command := exec.CommandContext(ctx, "python3", "-I", "../../hack/tools/go_tool.py", "previous-client")
	command.Stderr = os.Stderr
	program, err := command.Output()
	if err != nil {
		t.Fatal("cannot resolve pinned previous client", err)
	}
	binary := strings.TrimSpace(string(program))
	pin, err := os.ReadFile("../../.oberth/pins/previous-client.json")
	if err != nil {
		t.Fatal(err)
	}
	var release struct{ Version string }
	if err := json.Unmarshal(pin, &release); err != nil {
		t.Fatal(err)
	}
	version, err := exec.CommandContext(ctx, binary, "version").Output()
	if err != nil || !strings.HasPrefix(string(version), "oberth "+release.Version+" ") {
		t.Fatal("pinned previous release executable required", err)
	}
	return binary
}

func TestPreviousReleaseBridgeDisplaysProtocolFloor(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	binary := previousReleaseClient(t, ctx)
	run := stepmodel.RunSummary{ID: "1234567890abcdef1234567890abcdef", Status: stepmodel.RunRunning, Next: stepmodel.NextCall("run_wait", map[string]any{"id": "1234567890abcdef1234567890abcdef"})}
	notice := model.HeldNotice{RunID: run.ID, Step: "build", NodeID: "build-node", PodUID: "build-pod", Generation: 1, SecondsAfterOpen: 600, FirstCommand: stepmodel.NextCall("run_logs", map[string]any{"id": run.ID, "step": "build"})}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		// Real socket deadlines require the wall clock, not the recorder's clock.
		c.Runtime.Now = clock.RealClock{}.Now
		leasingServer(t, c)
		b.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Total: 1, Runs: []apicontract.RunRecord{{RunSummary: run}}}}
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &run, HeldNotices: []model.HeldNotice{notice}}}
	})
	server := httptest.NewTLSServer(f.server.Handler())
	defer server.Close()
	exchange := previousBridge(t, ctx, binary, server)
	checkRecordedHostTools(t, exchange, run)
	checkPreviousHoldNotice(t, exchange, run, notice)
}

func checkRecordedHostTools(t *testing.T, exchange previousExchange, run stepmodel.RunSummary) {
	t.Helper()
	var discovery struct{ SupportedVersions []string }
	exchange("server/discover", nil, &discovery)
	if !slices.Contains(discovery.SupportedVersions, apicontract.ProtocolVersion) {
		t.Fatal("previous client cannot discover protocol floor", discovery)
	}
	var listed struct{ Tools []struct{ Name string } }
	exchange("tools/list", nil, &listed)
	if !slices.ContainsFunc(listed.Tools, func(tool struct{ Name string }) bool { return tool.Name == "run_list" }) {
		t.Fatal("recorded host cannot list run_list", listed)
	}
	checkPreviousRunPage(t, exchange, run)
}

// leasingServer gives the server what a bridge books its agent lease with: a lease store and an agent caller.
func leasingServer(t *testing.T, c *api.Config) {
	t.Helper()
	db := testdb.Open(t, testdb.Options(c.Runtime.Now))
	c.AgentLeases, c.IssueSessions = db, db
	c.Auth = fake.NewAuth(apicontract.Caller{Actor: actor.Actor{Kind: "agent", AuthMethod: "bearer", Identity: "operator", Fingerprint: "fingerprint"}, CredentialID: "private-id"})
}

type previousExchange func(string, map[string]any, any)

func previousProfile(t *testing.T, server *httptest.Server) string {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "oberth", "previous")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	profile, _ := json.Marshal(map[string]any{"server_url": server.URL, "uplink": true})
	for name, raw := range map[string][]byte{
		"installation.json": profile,
		"token":             []byte("valid"),
		"ca.crt":            pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

func previousBridge(t *testing.T, ctx context.Context, binary string, server *httptest.Server) previousExchange {
	t.Helper()
	base := previousProfile(t, server)
	command := exec.CommandContext(ctx, binary, "mcp", "--profile", "previous")
	command.Env = []string{"HOME=" + base, "XDG_CONFIG_HOME=" + base, "OBERTH_PROFILE=previous"}
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = input.Close()
		_ = command.Wait()
	})
	return previousProtocol(t, json.NewEncoder(input), json.NewDecoder(output))
}

func previousProtocol(t *testing.T, encode *json.Encoder, decode *json.Decoder) previousExchange {
	t.Helper()
	sequence := 0
	return func(method string, params map[string]any, result any) {
		sequence++
		t.Helper()
		if params == nil {
			params = map[string]any{}
		}
		// Recorded modern-host metadata, with only the client name anonymized.
		// Keep it independent of ClientMetadata: the host sends no Oberth marker.
		params["_meta"] = json.RawMessage(recordedHostMetadata)
		if err := encode.Encode(map[string]any{"jsonrpc": "2.0", "id": sequence, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		var reply struct {
			JSONRPC string
			ID      int
			Error   json.RawMessage
			Result  json.RawMessage
		}
		if err := decode.Decode(&reply); err != nil {
			t.Fatal("previous bridge did not answer", method, err)
		}
		if reply.JSONRPC != "2.0" || reply.ID != sequence || len(reply.Error) != 0 {
			t.Fatalf("previous bridge refused %s: %s", method, reply.Error)
		}
		checkPreviousResultType(t, params, reply.Result)
		if err := json.Unmarshal(reply.Result, result); err != nil {
			t.Fatal("invalid previous bridge result", method, err)
		}
	}
}

func checkPreviousRunPage(t *testing.T, exchange previousExchange, run stepmodel.RunSummary) {
	t.Helper()
	var result json.RawMessage
	exchange("tools/call", map[string]any{"name": "run_list", "arguments": map[string]any{}}, &result)
	var page struct {
		Total int
		Runs  []struct {
			ID, Status string
			Next       *stepmodel.NextStep
		}
	}
	if json.Unmarshal(previousContent(t, result), &page) != nil || page.Total != 1 || len(page.Runs) != 1 || page.Runs[0].ID != run.ID || page.Runs[0].Status != string(run.Status) || page.Runs[0].Next == nil || page.Runs[0].Next.Name != run.Next.Name {
		t.Fatal("previous client lost run page", string(result))
	}
}

func checkPreviousHoldNotice(t *testing.T, exchange previousExchange, run stepmodel.RunSummary, notice model.HeldNotice) {
	t.Helper()
	var task struct {
		TaskID string `json:"taskId"`
		Status string
		Result json.RawMessage
	}
	exchange("tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": run.ID, "until": "held"}}, &task)
	if task.TaskID == "" || task.Status != "working" {
		t.Fatal("previous client did not attach hold observation", task)
	}
	exchange("tasks/get", map[string]any{"taskId": task.TaskID}, &task)
	var held struct {
		Run         *struct{ ID string }
		HeldNotices []struct {
			RunID        string `json:"run_id"`
			Step         string
			Generation   int64               `json:"hold_generation"`
			FirstCommand *stepmodel.NextStep `json:"first_command"`
		} `json:"held_notices"`
	}
	if task.Status != "completed" || json.Unmarshal(previousContent(t, task.Result), &held) != nil || held.Run == nil || held.Run.ID != run.ID || len(held.HeldNotices) != 1 {
		t.Fatal("previous client lost hold notice", task)
	}
	if got := held.HeldNotices[0]; got.RunID != notice.RunID || got.Step != notice.Step || got.Generation != notice.Generation {
		t.Fatal("previous client changed hold identity", got)
	} else {
		checkPreviousAdvice(t, got.FirstCommand, notice.FirstCommand)
	}
}

func previousContent(t *testing.T, raw json.RawMessage) []byte {
	t.Helper()
	var result struct {
		IsError bool
		Content []struct{ Type, Text string }
	}
	if json.Unmarshal(raw, &result) != nil || result.IsError || len(result.Content) == 0 || result.Content[0].Type != "text" {
		t.Fatal("previous client lost tool content", string(raw))
	}
	return []byte(result.Content[0].Text)
}

func checkPreviousResultType(t *testing.T, params map[string]any, raw json.RawMessage) {
	t.Helper()
	want := "complete"
	if params["name"] == "run_wait" {
		want = "task"
	}
	var result struct{ ResultType string }
	if json.Unmarshal(raw, &result) != nil || result.ResultType != want {
		t.Fatal("previous client received invalid result type", string(raw))
	}
}

func TestPreviousReleaseCLIReadsStructuredAdvice(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	binary := previousReleaseClient(t, ctx)
	run := stepmodel.RunSummary{ID: "1234567890abcdef1234567890abcdef", Status: stepmodel.RunRunning, Next: stepmodel.NextCall("run_wait", map[string]any{"id": "1234567890abcdef1234567890abcdef"})}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = clock.RealClock{}.Now
		b.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Total: 1, Runs: []apicontract.RunRecord{{RunSummary: run}}}}
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: run}}
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, NextCommand: stepmodel.NextCall("run_wait", map[string]any{"id": run.ID})}}}}}
	})
	server := httptest.NewTLSServer(f.server.Handler())
	defer server.Close()
	base := previousProfile(t, server)
	for _, row := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "list"}, "running"},
		{[]string{"run", "get", run.ID}, "next: oberth run wait " + run.ID},
		{[]string{"events", "wait", "--timeout-s=1"}, `next: run_wait {"id":"` + run.ID + `"}`},
	} {
		t.Run(strings.Join(row.args, "/"), func(t *testing.T) {
			command := exec.CommandContext(ctx, binary, row.args...)
			command.Env = []string{"HOME=" + base, "XDG_CONFIG_HOME=" + base, "OBERTH_PROFILE=previous"}
			output, err := command.CombinedOutput()
			if err != nil || !strings.Contains(string(output), run.ID) || !strings.Contains(string(output), row.want) {
				t.Fatal("previous client cannot read structured advice", string(output), err)
			}
		})
	}
}

func checkPreviousAdvice(t *testing.T, got, want *stepmodel.NextStep) {
	t.Helper()
	if got == nil || got.Name != want.Name {
		t.Fatal("previous bridge lost advice", got, want)
	}
}
