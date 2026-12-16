package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestPushOwnReleaseAndCancelCLIAndMCP(t *testing.T) {
	for _, transport := range []string{"CLI", "MCP"} {
		for _, tool := range []string{"run_cancel", "run_hold_release"} {
			for _, identity := range []string{"owner", "other", "operator"} {
				t.Run(transport+"/"+tool+"/"+identity, func(t *testing.T) {
					checkPushOwnRelease(t, transport, tool, identity)
				})
			}
		}
	}
}

func checkPushOwnRelease(t *testing.T, transport, tool, identity string) {
	t.Helper()
	f := newHeldStatusFixture(t)
	f.observe(t)
	configurePushOwnRelease(f)
	who := f.caller()
	who.CredentialID = "operator"
	who.Actor.Identity = f.run.Origin.Actor
	who.Actor.Admin = identity == "operator"
	if identity != "operator" {
		who.Actor.Scope = []string{":push", f.run.Repo}
	}
	if identity != "owner" {
		who.Actor.Identity = "other-operator"
	}
	app, _, _ := fixtureCaller(t, f.svc.Bindings(), who)
	args := map[string]any{"id": f.run.ID, "reason": "superseded"}
	words := []string{"run", "cancel", f.run.ID, "--reason", "superseded"}
	if tool == "run_hold_release" {
		args["step"], args["category"] = "build", "infra"
		words = []string{"run", "hold", "release", f.run.ID, "--step", "build", "--category", "infra", "--reason", "superseded"}
	}
	if transport == "CLI" {
		checkPushOwnCLI(t, app, words, identity != "other")
	} else {
		payload, refused := pushOwnMCP(t, app, tool, args)
		if refused != (identity == "other") {
			t.Fatal("MCP ownership result", string(payload), refused)
		}
		if refused {
			var problem struct{ Code, Reason, Remedy string }
			if json.Unmarshal(payload, &problem) != nil || problem.Code != "forbidden" || problem.Reason != "This operation requires more authority." || problem.Remedy != "Use an identity authorized for this operation." {
				t.Fatal("MCP foreign run refusal changed", string(payload))
			}
		}
	}
	checkPushOwnAudit(t, f, who, tool)
}

func checkPushOwnAudit(t *testing.T, f *heldStatusFixture, who apicontract.Caller, tool string) {
	t.Helper()
	action, detail := "run.cancel", "superseded"
	if tool == "run_hold_release" {
		action, detail = "run.assist", `"Operation":"abandon"`
	}
	allowed := !who.Actor.PushOnly() || who.Actor.Identity == f.run.Origin.Actor

	audits, _, err := f.owner.c.store.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, audit := range audits {
		if audit.Action == action && audit.ResourceID == f.run.ID && strings.Contains(audit.Details, detail) {
			found = true
			if !allowed || audit.Actor != who.Actor.Identity || !strings.Contains(audit.Details, "superseded") {
				t.Fatal("action lost actor or reason", audit)
			}
		}
	}
	if found != allowed {
		t.Fatal("action audit missing or unauthorized", action, found)
	}
}

func pushOwnMCP(t *testing.T, app application, tool string, args map[string]any) (json.RawMessage, bool) {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": tool, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	params, err = apicontract.WithClientMetadata(params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"ownership"`), Method: "tools/call", Params: params}
	body, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer valid")
	reply, err := app.config.Transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	var response json.RawMessage
	if err := json.NewDecoder(reply.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	payload, refused, _, err := apicontract.ToolPayloadForID(response, wire.ID)
	if err != nil {
		t.Fatal("MCP reply", string(response), err)
	}
	return payload, refused
}

func checkPushOwnCLI(t *testing.T, app application, words []string, allowed bool) {
	t.Helper()
	var diagnostic bytes.Buffer
	app.diagnostic = &diagnostic
	code := app.run(t.Context(), words)
	if allowed {
		if code != 0 {
			t.Fatal("authorized action refused", code, diagnostic.String())
		}
	} else if code != 1 || diagnostic.String() != "This operation requires more authority.\nUse an identity authorized for this operation.\n" {
		t.Fatal("foreign run refusal changed", code, diagnostic.String())
	}
}

func configurePushOwnRelease(f *heldStatusFixture) {
	pods := f.config.Pods.(*argofake.Pods)
	original := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "release" {
			_, err := fmt.Fprint(q.Err, `oberth-hold: {"t":"closed","generation":1,"operation_id":"abandon"}`)
			return err
		}
		return original(ctx, q)
	}
}
