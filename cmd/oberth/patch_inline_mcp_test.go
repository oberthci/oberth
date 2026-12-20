package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Real stdio bridge, HTTP/MCP handler, service, SQLite and native patch reader;
// only the held Pod transport and authored command results are simulated.
func TestProductionMCPInlineHoldChain(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "root")
	f, helper := productionHoldChain(t, true, "inline")
	call, base := inlinePatchMCP(t, f)
	var digest string
	for generation := int64(1); generation <= 2; generation++ {
		f.status.observe(t)
		var holds apicontract.HoldPage
		decodeInlineMCP(t, call("run_hold_list", apicontract.RunHoldListArgs{ID: f.status.run.ID}), &holds)
		if len(holds.Holds) != 1 || !holds.Holds[0].Actionable {
			t.Fatal("MCP lost actionable hold")
		}
		h := holds.Holds[0]
		call("run_hold_claim", apicontract.RunHoldClaimArgs{Agent: "worker", ID: f.status.run.ID, Step: h.Step, HoldGeneration: h.Generation})
		var result apicontract.ExecResult
		decodeInlineMCP(t, call("run_hold_exec", apicontract.RunHoldExecArgs{Agent: "worker", ID: f.status.run.ID, Step: h.Step, Argv: []string{"true"}}), &result)
		if result.ExitCode != 0 {
			t.Fatal("MCP inspection failed")
		}
		payload := call("run_patch", apicontract.RunPatchArgs{ID: f.status.run.ID, Step: h.Step})
		digest = checkInlineMCPPatch(t, payload, *f.status.run.CommitSHA, generation)
		call("run_resume", apicontract.RunResumeArgs{Agent: "worker", ID: f.status.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
		f.checkCheckpoint(t, generation, digest)
		helper.results = append(helper.results, model.HoldResult{Generation: generation, OperationID: fmt.Sprintf("cycle-%d", generation), Outcome: "failed", ExitCode: 1})
		helper.generation++
		helper.running = false
	}
	f.finish(t, helper, digest)
	var record apicontract.RunRecord
	decodeInlineMCP(t, call("run_get", apicontract.RunGetArgs{ID: f.status.run.ID}), &record)
	if record.Status != stepmodel.RunPassed || helper.execs != 2 || helper.reruns != 2 || helper.Deletes != 0 {
		t.Fatal("MCP chain did not pass in the same Pod")
	}
	assertInlineHoldLease(t, f)
	if _, err := os.Stat(filepath.Join(base, "credentials")); !os.IsNotExist(err) {
		t.Fatal("MCP wrote patch credentials", err)
	}
}

func assertInlineHoldLease(t *testing.T, f *productionChain) {
	t.Helper()
	db := f.status.owner.c.store
	leases, err := db.LiveAgentLeases(t.Context(), fake.NewClock().Now())
	if err != nil {
		t.Fatal(err)
	}
	var workerLease string
	for _, lease := range leases {
		if lease.Label.Agent == "worker" {
			workerLease = lease.ID
		}
	}
	if len(leases) != 2 || workerLease == "" {
		t.Fatal("expected a registered root and hold worker")
	}
	rows, err := db.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"claim": 2, "exec": 2, "resume": 2}
	for _, r := range rows {
		if r.Action != "run.assist" || r.ResourceID != f.status.run.ID {
			continue
		}
		var details struct {
			stateport.HoldAudit
			Lease model.AgentLeaseAttribution
		}
		if err := json.Unmarshal([]byte(r.Details), &details); err != nil {
			t.Fatal(err)
		}
		if details.Cycle == nil {
			continue
		}
		operation := details.Cycle.Operation
		if _, ok := want[operation]; !ok {
			continue
		}
		if r.Actor != f.status.run.Origin.Actor || details.Lease.ID != workerLease || details.Lease.Agent != "worker" {
			t.Errorf("%s audit lost the worker lease", operation)
		}
		want[operation]--
	}
	for operation, remaining := range want {
		if remaining != 0 {
			t.Errorf("%s audit count differs by %d", operation, remaining)
		}
	}
}

func checkInlineMCPPatch(t *testing.T, payload json.RawMessage, commit string, generation int64) string {
	t.Helper()
	var page apicontract.RunPatch
	decodeInlineMCP(t, payload, &page)
	if !page.Available || !page.Complete || !strings.Contains(page.Patch, "+fix 1") || generation == 2 && !strings.Contains(page.Patch, "+fix 2") {
		t.Fatal("MCP patch was not received inline")
	}
	if strings.Contains(string(payload), "patch_file") {
		t.Fatal("MCP returned a profile file")
	}
	digest := sourcecontract.Digest([]byte(page.Patch))
	if page.SHA256 != digest || page.BaseCommit != commit {
		t.Fatal("MCP patch lost digest or base")
	}
	return digest
}

func decodeInlineMCP(t *testing.T, data json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatal(err)
	}
}

func inlinePatchMCP(t *testing.T, f *productionChain) (func(string, any) json.RawMessage, string) {
	t.Helper()
	cfg := inlinePatchMCPProfile(t, f)
	base := cfg.Base
	input, writer := io.Pipe()
	reader, output := io.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		err := client.Bridge(ctx, input, output, cfg)
		// An early bridge exit fails the next call at once instead of blocking on an unread pipe.
		exited := fmt.Errorf("MCP bridge exited: %w", err)
		_ = input.CloseWithError(exited)
		_ = output.CloseWithError(exited)
		done <- err
	}()
	t.Cleanup(func() { cancel(); _ = writer.Close(); _ = reader.Close(); <-done })
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), apicontract.RPCReplyBytes(apicontract.ResponseBytes)+1)
	sequence := 0
	call := func(name string, args any) json.RawMessage {
		t.Helper()
		sequence++
		id := json.RawMessage(fmt.Sprint(sequence))
		wire := inlinePatchWire(t, name, args, id)
		if _, err := writer.Write(append(wire, '\n')); err != nil {
			t.Fatal(err)
		}
		for scanner.Scan() {
			var reply struct{ ID json.RawMessage }
			if err := json.Unmarshal(scanner.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			if len(reply.ID) == 0 {
				continue
			}
			payload, refused, _, err := apicontract.ToolPayloadForID(scanner.Bytes(), id)
			if err != nil || refused {
				t.Fatalf("MCP %s refused: %s (%v)", name, scanner.Bytes(), err)
			}
			return payload
		}
		t.Fatal("MCP bridge ended", scanner.Err())
		return nil
	}
	return call, base
}

func inlinePatchMCPProfile(t *testing.T, f *productionChain) client.BridgeConfig {
	t.Helper()
	caller := f.status.pusher()
	caller.Actor.Kind, caller.Actor.Admin = "agent", false
	caller.CredentialID = "hold-uplink"
	app, _, _ := fixtureAgentLeases(t, f.status.svc.Bindings(), caller, f.status.owner.c.store)
	base := t.TempDir()
	// TempDir permissions depend on umask; installed profile roots are private.
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "test")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"installation.json": `{"server_url":"https://127.0.0.1","uplink":true}`, "token": "valid"} {
		if err := client.WritePrivate(filepath.Join(dir, name), []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	return client.BridgeConfig{Config: app.config, Base: base, Profile: "test"}
}

func TestInlinePatchRejectsRunSecrets(t *testing.T) {
	for _, mode := range []string{"content", "filename", "resolution-unavailable"} {
		t.Run(mode, func(t *testing.T) { checkInlinePatchSecret(t, mode) })
	}
}

func checkInlinePatchSecret(t *testing.T, mode string) {
	t.Helper()
	f, _ := productionHoldChain(t, false, "inline")
	config := f.status.config
	config.PatchSecrets = func(_ context.Context, r stateport.Run) ([][]byte, error) {
		if r.ID != f.status.run.ID {
			t.Fatal("patch secret resolver used another run")
		}
		if mode == "resolution-unavailable" {
			return nil, errors.New("synthetic-secret-resolution-cause")
		}
		value := "fix 1"
		if mode == "filename" {
			value = "fix-1.txt"
		}
		return [][]byte{[]byte(value)}, nil
	}
	f.status = heldStatusFor(t, f.status.owner, config, f.status.run.ID)
	f.status.observe(t)
	cfg := inlinePatchMCPProfile(t, f)
	wire := inlinePatchWire(t, "run_patch", apicontract.RunPatchArgs{ID: f.status.run.ID, MaxBytes: 1}, json.RawMessage(`1`))
	var output bytes.Buffer
	if err := client.Bridge(t.Context(), strings.NewReader(string(wire)+"\n"), &output, cfg); err != nil {
		t.Fatal(err)
	}
	payload, refused, _, err := apicontract.ToolPayloadForID(bytes.TrimSpace(output.Bytes()), json.RawMessage(`1`))
	if err != nil || !refused {
		t.Fatal("secret patch was not refused by MCP", err)
	}
	reason := assistpatch.SecretReason
	if mode == "resolution-unavailable" {
		reason = "patch secret check unavailable"
	}
	if !bytes.Contains(payload, []byte(reason)) {
		t.Fatal("MCP refused before checking the patch", string(payload))
	}
	assertInlinePatchSecretAbsent(t, payload)
	checkInlineSecretCLI(t, f, reason)
	checkInlineSecretAPI(t, f, reason)
}

func assertInlinePatchSecretAbsent(t *testing.T, data []byte) {
	t.Helper()
	for _, value := range []string{"fix 1", "fix-1.txt", "synthetic-secret-resolution-cause", `"patch":`, `"patch_file":`} {
		if bytes.Contains(data, []byte(value)) {
			t.Fatal("refused patch disclosed source, metadata or secret resolution cause")
		}
	}
}

func inlinePatchWire(t *testing.T, name string, args any, id json.RawMessage) []byte {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	params, err = apicontract.WithClientMetadata(params)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(apicontract.MCPRequest{JSONRPC: "2.0", ID: id, Method: "tools/call", Params: params})
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func checkInlineSecretCLI(t *testing.T, f *productionChain, reason string) {
	t.Helper()
	caller := f.status.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.status.svc.Bindings(), caller)
	if code := app.run(t.Context(), []string{"run", "patch", f.status.run.ID, "--max-bytes", "1", "--json"}); code != 1 {
		t.Fatal("secret patch was not refused by CLI", code)
	}
	if !strings.Contains(out.String()+diagnostic.String(), reason) {
		t.Fatal("CLI refused before checking the patch", out.String(), diagnostic.String())
	}
	assertInlinePatchSecretAbsent(t, out.Bytes())
	assertInlinePatchSecretAbsent(t, diagnostic.Bytes())
}

func checkInlineSecretAPI(t *testing.T, f *productionChain, reason string) {
	t.Helper()

	server := liveLogAPI(t, f.status.svc.Bindings())
	request := httptest.NewRequest("GET", "/api/runs/"+f.status.run.ID+"/patch?max_bytes=1", nil)
	request.Header.Set("MCP-Protocol-Version", apicontract.ProtocolVersion)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code < 400 {
		t.Fatal("secret patch was not refused by API", reply.Code)
	}
	if !bytes.Contains(reply.Body.Bytes(), []byte(reason)) {
		t.Fatal("API refused before checking the patch", reply.Body.String())
	}
	assertInlinePatchSecretAbsent(t, reply.Body.Bytes())
}
