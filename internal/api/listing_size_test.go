package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAgentListingByteBudget(t *testing.T) {
	f := setup(t, nil)
	caller := admin()
	caller.Actor.Kind, caller.Actor.Admin = "agent", false
	f.auth.Set(caller, nil)
	raw, tools := readWireListing(t, f)
	t.Logf("agent tools/list: %d bytes, %d tools", len(raw), len(tools))
	if len(raw) >= 50000 || bytes.Contains(raw, []byte(`"outputSchema"`)) {
		t.Errorf("agent tools/list must be below 50,000 bytes and omit outputSchema")
	}
	assertListedInputs(t, f, caller, tools)
}

func assertListedInputs(t *testing.T, f *fixture, caller apicontract.Caller, tools []apicontract.Metadata) {
	t.Helper()
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	schemas := make(map[string]apicontract.Schema, len(tools))
	for _, tool := range tools {
		schemas[tool.Name] = tool.InputSchema
	}
	for _, d := range apicontract.Definitions(f.bindings) {
		if d.Name == "client_renew" || !d.Access.Allows(caller.Actor) {
			continue
		}
		want, err := json.Marshal(r.TestToolMetadata(d.Name).InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(schemas[d.Name])
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s input schema changed: %s (%v)", d.Name, got, err)
		}
		delete(schemas, d.Name)
	}
	if len(schemas) != 0 {
		t.Errorf("unexpected listed tools: %v", schemas)
	}
}

func readWireListing(t *testing.T, f *fixture) ([]byte, []apicontract.Metadata) {
	t.Helper()
	w := request(f, "POST", "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	var envelope struct {
		Result struct{ Tools []apicontract.Metadata }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || w.Code != 200 || len(envelope.Result.Tools) == 0 {
		t.Fatal("invalid tools/list", w.Code, err)
	}
	return w.Body.Bytes(), envelope.Result.Tools
}

func TestCertificateRenewalIsCallOnly(t *testing.T) {
	f := setup(t, nil)
	for _, scope := range [][]string{nil, {":push"}, {"origin/team/widget"}} {
		caller := admin()
		caller.Actor.Scope = scope
		f.auth.Set(caller, nil)
		raw, _ := readWireListing(t, f)
		if bytes.Contains(raw, []byte(`"name":"client_renew"`)) {
			t.Errorf("client_renew was listed for scope %v", scope)
		}
	}
	f.auth.Set(admin(), nil)
	assertSuccess(t, rpc(f, "client_renew", apicontract.ClientRenewArgs{CSR: "example request"}))
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	caller := admin()
	caller.AgentLease = stateport.AgentLease{ID: "example-lease"}
	_, err = r.Invoke(t.Context(), caller, "client_renew", json.RawMessage(`{"csr":"example request"}`))
	var problem *publicerr.Error
	if !errors.As(err, &problem) || problem.Code() != publicerr.Forbidden {
		t.Fatal("leased renewal authority changed", err)
	}
}
