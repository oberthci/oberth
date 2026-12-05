package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAccessListInvalidGrantCommandsStayWhole(t *testing.T) {
	repo := "origin/team/" + strings.Repeat("long-repository-", 8)
	id := "store_path:" + repo + ":.oberth/build.yaml::registry/it's-key:"
	revoke := publicerr.AccessRevokeIDCommand(repo, id)
	allow := publicerr.AccessAllowCommand("", publicerr.Grant{Repo: repo, File: ".oberth/build.yaml", Path: "registry/it's-key"})
	warning := "Grant account is invalid.\nGrant: " + id + "\nRun " + revoke + "; correct the grant selectors, then run " + allow + "."
	bindings := fake.Bindings()
	bindings.AccessList.Handler = &fake.Handler[apicontract.AccessListArgs, apicontract.GrantPage]{Value: apicontract.GrantPage{Grants: []apicontract.Grant{{ID: id, Repo: repo, Warning: warning}}}}
	app, out, diagnostic := fixture(t, bindings)
	if code := app.run(t.Context(), []string{"access", "list", "--repo", repo}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	for _, command := range []string{revoke, allow} {
		if !strings.Contains(out.String(), command) {
			t.Fatal("command or its quoted arguments folded", command, out.String())
		}
	}
	// Copy the displayed command through the shell, then the real CLI decoder.
	start := strings.Index(out.String(), revoke)
	copied := out.String()[start : start+len(revoke)]
	parsed, err := exec.CommandContext(t.Context(), "sh", "-c", `oberth() { printf '%s\0' "$@"; }; `+copied).Output()
	if err != nil {
		t.Fatal("displayed command cannot be pasted", err)
	}
	handler := &fake.Handler[apicontract.AccessRevokeArgs, apicontract.Receipt]{Value: apicontract.Receipt{State: "revoked"}}
	bindings.AccessRevoke.Handler = handler
	app, _, diagnostic = fixture(t, bindings)
	args := strings.Split(strings.TrimSuffix(string(parsed), "\x00"), "\x00")
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal("pasted revoke refused", code, diagnostic.String())
	}
	input, _, calls := handler.Observed()
	if calls != 1 || len(input) != 1 || input[0].Repo != repo || input[0].GrantID != id {
		t.Fatal("pasted revoke changed selectors", input, calls)
	}
}
