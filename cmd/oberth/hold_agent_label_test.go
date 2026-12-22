package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func bookedHoldCLI(t *testing.T, f *productionChain) (application, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	caller := f.status.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureAgentLeases(t, f.status.svc.Bindings(), caller, f.status.owner.c.store)
	previous := app.env
	app.env = func(key string) string {
		if key == "OBERTH_AGENT" {
			return "booked-label"
		}
		return previous(key)
	}
	return app, out, diagnostic
}

func TestHoldAgentLabelCLI(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	f.status.observe(t)
	app, out, diagnostic := bookedHoldCLI(t, f)
	for _, jsonMode := range []bool{false, true} {
		out.Reset()
		diagnostic.Reset()
		args := []string{"run", "hold", "claim", f.status.run.ID, "[2].unit", "--hold-generation", "1", "--agent", "private-label"}
		if jsonMode {
			args = append(args, "--json")
		}
		if code := app.run(t.Context(), args); code != 1 {
			t.Fatal(code, out.String(), diagnostic.String())
		}
		text := diagnostic.String()
		if jsonMode {
			text = out.String()
			if !json.Valid(out.Bytes()) || diagnostic.Len() != 0 {
				t.Fatal(out.String(), diagnostic.String())
			}
		}
		assertHoldLabelRefusal(t, text)
	}
	if helper.execs != 0 || helper.reruns != 0 {
		t.Fatal("refusal dispatched work")
	}
	checkHoldLabelEnvironmentRemedy(t, f, app)
}

func checkHoldLabelEnvironmentRemedy(t *testing.T, f *productionChain, app application) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	app.out, app.diagnostic = &out, &diagnostic
	// Follow the environment remedy without changing the requested label.
	fallback := app.env
	app.env = func(key string) string {
		if key == "OBERTH_AGENT" {
			return "private-label"
		}
		return fallback(key)
	}
	out.Reset()
	diagnostic.Reset()
	if code := app.run(t.Context(), []string{"run", "hold", "claim", f.status.run.ID, "[2].unit", "--hold-generation", "1", "--agent", "private-label"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	rows := holdLeaseRows(t, f)
	if len(rows) != 1 || rows[0].lease.Agent != "private-label" {
		t.Fatal("remedy did not book the requested label", rows)
	}
}

func TestHoldAgentLabelRESTAndMCP(t *testing.T) {
	for _, surface := range []string{"REST", "MCP"} {
		t.Run(surface, func(t *testing.T) { checkHoldLabelSurface(t, surface) })
	}
}

func checkHoldLabelSurface(t *testing.T, surface string) {
	t.Helper()
	f, _ := productionHoldChain(t, false, "inline")
	f.status.observe(t)
	args := apicontract.RunHoldClaimArgs{ID: f.status.run.ID, Step: "[2].unit", HoldGeneration: 1, Agent: "private-label"}
	bindings := f.status.svc.Bindings()
	// Hold writes have no built-in REST route. Feed the real service refusal
	// through the existing REST read adapter to pin its error serialization.
	bindings.RunGet.Handler = apicontract.HandlerFunc[apicontract.RunGetArgs, apicontract.RunRecord](func(ctx context.Context, c apicontract.Caller, _ apicontract.RunGetArgs) (apicontract.Call[apicontract.RunRecord], error) {
		_, err := f.status.svc.PrepareRunHoldClaim(ctx, c, args)
		return nil, err
	})
	caller := f.status.caller()
	caller.CredentialID = "operator"
	app, _, _ := fixtureAgentLeases(t, bindings, caller, f.status.owner.c.store)
	if surface == "MCP" {
		raw, refused := bookedHoldTool(t, app, "run_hold_claim", args)
		if !refused {
			t.Fatal(string(raw))
		}
		assertHoldLabelRefusal(t, string(raw))
		return
	}
	req := httptest.NewRequest("GET", "https://127.0.0.1/api/runs/"+args.ID, nil)
	raw, status := bookedHoldRequest(t, app, req)
	if status != http.StatusBadRequest {
		t.Fatal(status, string(raw))
	}
	assertHoldLabelRefusal(t, string(raw))
}

func bookedHoldRequest(t *testing.T, app application, req *http.Request) ([]byte, int) {
	t.Helper()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer valid")
	req.Header.Set(apicontract.CommandLeaseHeader, "book invented-member-1234")
	req.Header.Set(apicontract.CommandLeaseAgentHeader, "booked-label")
	reply, err := app.config.Transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(reply.Body)
	_ = reply.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return raw, reply.StatusCode
}

func bookedHoldTool(t *testing.T, app application, name string, args any) (json.RawMessage, bool) {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	params, err = apicontract.WithClientMetadata(params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params}
	body, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(body))
	req.Header = wire.Headers()
	raw, _ := bookedHoldRequest(t, app, req)
	payload, refused, _, err := apicontract.ToolPayloadForID(raw, wire.ID)
	if err != nil {
		t.Fatal(string(raw), err)
	}
	return payload, refused
}

func assertHoldLabelRefusal(t *testing.T, text string) {
	t.Helper()
	for _, phrase := range []string{"--agent label must equal the lease label.", "Set OBERTH_AGENT to the --agent label, or drop --agent."} {
		if !strings.Contains(text, phrase) {
			t.Fatal(text)
		}
	}
	for _, private := range []string{"booked-label", "private-label", "not authorized"} {
		if strings.Contains(text, private) {
			t.Fatal("refusal leaked labels or wrong cause", text)
		}
	}
}

func TestPrintedHoldCommandsUseBookedLabel(t *testing.T) {
	for _, source := range []string{"notice", "run_get", "skill"} {
		t.Run(source, func(t *testing.T) { checkPrintedHoldLabel(t, source) })
	}
}

func checkPrintedHoldLabel(t *testing.T, source string) {
	t.Helper()
	f, helper := productionHoldChain(t, false, "inline")
	f.status.observe(t)
	app, out, diagnostic := bookedHoldCLI(t, f)
	run := func(words ...string) string {
		t.Helper()
		out.Reset()
		diagnostic.Reset()
		if code := app.run(t.Context(), words); code != 0 {
			t.Fatal(words, code, out.String(), diagnostic.String())
		}
		return out.String()
	}
	var commands []string
	switch source {
	case "notice":
		text := run("run", "wait", f.status.run.ID, "--until", "held")
		commands = []string{cliHoldNext(t, text, "log"), cliHoldNext(t, text, "run resume")}
	case "run_get":
		commands = []string{printedRunGetHoldCommand(t, f, run)}
	case "skill":
		args := skillHoldResume(t)
		args["id"], args["step"], args["pod_uid"] = f.status.run.ID, "[2].unit", "held-pod-uid"
		raw, refused := bookedHoldTool(t, app, "run_resume", args)
		if refused {
			t.Fatal(string(raw))
		}
	}
	for _, command := range commands {
		pasteBookedHoldCommand(t, app, run, command)
	}
	checkPrintedHoldDispatch(t, f, helper, source)
}

func printedRunGetHoldCommand(t *testing.T, f *productionChain, run func(...string) string) string {
	t.Helper()
	var page apicontract.HoldPage
	rawPage := run("run", "hold", "list", f.status.run.ID, "--json")
	if err := json.Unmarshal([]byte(rawPage), &page); err != nil || len(page.Holds) != 1 {
		t.Fatal(rawPage, err)
	}
	h := page.Holds[0]
	// The log fixture seeds progress without native observation provenance.
	// Bind the running attempt as heldStatusFor does before reading run_get.
	saveReaderStep(t, serverLogs{f.status.owner}, f.status.run, stepmodel.RunStep{Path: h.Step, Name: "unit", Status: stepmodel.StepRunning, AttemptCount: 1,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.status.run.Origin.NativeUID()},
		Attempts:   []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}})
	var result apicontract.RunRecord
	raw := run("run", "get", f.status.run.ID, "--view", "full", "--json")
	if err := json.Unmarshal([]byte(raw), &result); err != nil || len(result.Holds) != 1 {
		t.Fatal(raw, err)
	}
	return firstCommandText(result.Holds[0].FirstCommand)
}

func pasteBookedHoldCommand(t *testing.T, app application, run func(...string) string, command string) {
	t.Helper()
	words, ok := shellWords(command)
	if !ok || len(words) < 2 || words[0] != "oberth" {
		t.Fatal(command)
	}
	t.Log("pasting", command)
	if words[1] == "log" {
		pasteBookedHoldLog(t, app, command, words[1:])
		return
	}
	run(words[1:]...)
}

func checkPrintedHoldDispatch(t *testing.T, f *productionChain, helper *productionHelper, source string) {
	t.Helper()
	expected := 0
	if source != "run_get" {
		expected = 1
	}
	if helper.reruns != expected || helper.execs != 0 {
		t.Fatal("unexpected dispatch", helper.reruns, helper.execs)
	}
	if source == "run_get" {
		return
	}
	rows := holdLeaseRows(t, f)
	if len(rows) != 1 || rows[0].lease.Agent != "booked-label" {
		t.Fatal("printed command lost the booked label", rows)
	}
}

func skillHoldResume(t *testing.T) map[string]any {
	t.Helper()
	instructions, err := os.ReadFile("../../internal/api/skills/oberth-ci/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(instructions), "Claim/exec/resume: omit agent to use the lease label, or match it.") {
		t.Fatal("skill entry point requires a potentially mismatched label")
	}
	raw, err := os.ReadFile("../../internal/api/skills/oberth-ci/references/fix-resume.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "Omit agent or match the lease label.") {
		t.Fatal("skill requires a potentially mismatched label")
	}
	recipe := regexp.MustCompile("`run_resume ([^`]+)`").FindStringSubmatch(string(raw))
	if len(recipe) != 2 {
		t.Fatal("skill lacks resume recipe")
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(recipe[1]), &args); err != nil {
		t.Fatal(err)
	}
	return args
}

func pasteBookedHoldLog(t *testing.T, app application, command string, words []string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out bytes.Buffer
	app.out = writeFunc(func(p []byte) (int, error) {
		n, err := out.Write(p)
		if strings.Contains(out.String(), "unit: original failure") {
			cancel()
		}
		return n, err
	})
	if code := app.run(ctx, words); code != 130 || !strings.Contains(out.String(), "unit: original failure") {
		t.Fatal(command, code, out.String())
	}
}
