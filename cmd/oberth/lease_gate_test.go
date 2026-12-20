package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// Only what a client asks before it has a lease is free. The methods come from
// the dispatcher, so a new one needs a lease until this list names it.
func TestEveryServerMethodNeedsALeaseUnlessListed(t *testing.T) {
	_, _, server, _ := leaseFixtureAPI(t, leaseFixtureStore(t), fake.Bindings())
	free := []string{"server/discover", "ping", "tools/list", "skills/list", "skills/get", "resources/list"}
	methods := append(dispatchedMethods(t), "prompts/list", "prompts/get", "completion/complete", "resources/templates/list", "invented/method")
	for _, name := range free {
		if !slices.Contains(methods, name) {
			t.Errorf("the server does not know the free method %s", name)
		}
	}
	for _, method := range methods {
		params := map[string]any{"_meta": apicontract.ClientMetadata()}
		switch method {
		case "tools/call", "prompts/get":
			params["name"] = "run_list"
		case "resources/read":
			params["uri"] = "run://12345678"
		case "tasks/get", "tasks/update", "tasks/cancel":
			params["taskId"] = "12345678"
		}
		reply := leaseFixtureRPC(t, server, leaseFixtureCall{method: method, params: params})
		refused := reply.status == http.StatusForbidden && strings.Contains(reply.body, apicontract.AgentLeaseRequiredReason)
		if refused == slices.Contains(free, method) {
			t.Errorf("%s without a lease: HTTP %d: %.200s", method, reply.status, reply.body)
		}
	}
	for _, definition := range apicontract.Definitions(apicontract.Bindings{}) {
		params := map[string]any{"name": definition.Name, "arguments": map[string]any{}, "_meta": apicontract.ClientMetadata()}
		reply := leaseFixtureRPC(t, server, leaseFixtureCall{method: "tools/call", params: params})
		if strings.Contains(reply.body, apicontract.AgentLeaseRequiredReason) != apicontract.CommandNeedsLease(definition.Name) {
			t.Errorf("tool %s without a lease: HTTP %d: %.200s", definition.Name, reply.status, reply.body)
		}
	}
	skill := map[string]any{"uri": "skill://oberth/unknown", "_meta": apicontract.ClientMetadata()}
	if reply := leaseFixtureRPC(t, server, leaseFixtureCall{method: "resources/read", params: skill}); strings.Contains(reply.body, "lease") {
		t.Errorf("a skill needs no lease: HTTP %d: %.200s", reply.status, reply.body)
	}
}

func dispatchedMethods(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../../internal/api/rpc.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var methods []string
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Name.Name != "dispatchRPC" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if clause, ok := n.(*ast.CaseClause); ok {
				for _, e := range clause.List {
					name, err := strconv.Unquote(e.(*ast.BasicLit).Value)
					if err != nil {
						t.Fatal(err)
					}
					methods = append(methods, name)
				}
			}
			return true
		})
	}
	if len(methods) < 8 {
		t.Fatal("the dispatcher was not read", methods)
	}
	return methods
}

// A person needs no lease, so a table that cannot store one refuses only agents.
func TestPersonReadsWhileLeasesCannotBeStored(t *testing.T) {
	state := leaseFixtureStore(t)
	environment, _, _, auth := leaseFixtureAPI(t, state, fake.Bindings())
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	binary := composeBinary(t)
	auth.Set(apicontract.Caller{Actor: actor.Actor{Identity: "operator", Kind: "operator", Admin: true}, CredentialID: "operator-credential"}, nil)
	if output, err := leaseRunGet(t.Context(), binary, environment).CombinedOutput(); err != nil {
		t.Fatalf("person's command: %v: %s", err, output)
	}
}
