package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAccessPresenceAndPutGuidanceUseExistingOutput(t *testing.T) {
	command := publicerr.SecretPutCommand(publicerr.Grant{Repo: "origin/team/widget", File: ".oberth/build.yaml", Step: "build", Path: "registry/key", DefaultBranchOnly: true})
	grant := apicontract.Grant{Repo: "origin/team/widget", File: ".oberth/build.yaml", Step: "build", Path: "registry/key", Status: "approved", DefaultBranchOnly: true,
		Presence: []apicontract.Check{{Name: "default-account", State: "missing"}}, Warning: "Secret value is absent.\nAccount: default-account\n" + publicerr.AdministratorLine(command)}
	for _, jsonMode := range []bool{false, true} {
		b := fake.Bindings()
		b.AccessList.Handler = &fake.Handler[apicontract.AccessListArgs, apicontract.GrantPage]{Value: apicontract.GrantPage{Grants: []apicontract.Grant{grant}}}
		b.AccessAllow.Handler = &fake.Handler[apicontract.AccessAllowArgs, apicontract.Grant]{Value: grant}
		app, out, diagnostic := fixture(t, b)
		for _, args := range [][]string{{"access", "list", "--repo", grant.Repo}, {"access", "allow", grant.Repo, grant.File, grant.Step, grant.Path, "--default-branch-only"}} {
			if jsonMode {
				args = append(args, "-o", "json")
			}
			if code := app.run(t.Context(), args); code != 0 || diagnostic.Len() != 0 {
				t.Fatal("access output failed", code, diagnostic.String())
			}
			text := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range []string{"missing", "default-account", "--default-branch-only", "registry/key"} {
				if !strings.Contains(text, want) {
					t.Fatal("presence or put guidance missing", want, text)
				}
			}
			out.Reset()
		}
	}
}

func TestSecretStepMissingValueKeepsPathAndAdministratorRemedy(t *testing.T) {
	app, out, diagnostic := fixture(t, fake.Bindings())
	app.secretExec = func(context.Context, installationRequest, io.Reader, io.Writer) error {
		p := publicerr.New(publicerr.NotFound, "No value is stored for this path.", "An administrator stores one for this repository, file and step with secret put.", nil)
		p.Context = []string{"Path: registry/key"}
		return p.WithCommand(publicerr.SecretPutCommand(publicerr.Grant{Repo: "<repo>", File: "<file>", Step: "<step>", Path: "registry/key"}))
	}
	if code := app.run(t.Context(), []string{"secretstore", "exec", "--", "unused"}); code != 1 || out.Len() != 0 {
		t.Fatal("missing value did not refuse the step", code, out.String())
	}
	text := strings.Join(strings.Fields(diagnostic.String()), " ")
	for _, want := range []string{"No value is stored for this path.", "Path: registry/key", "Administrator: oberth secret put --repo '<repo>' --file '<file>' --step '<step>' 'registry/key' < <value-file>"} {
		if !strings.Contains(text, want) {
			t.Fatal("step refusal omitted path or remedy", want, diagnostic.String())
		}
	}
}

func TestSecretPutCommandAcceptsLiteralFlagLikePaths(t *testing.T) {
	for _, path := range []string{"-key", "--step=other", "--", "--json", "--help", "--detail", "-o", "--url=https://other", "--token-file=/tmp/t"} {
		app, _, diagnostic := fixture(t, fake.Bindings())
		called := false
		app.install = func(_ context.Context, r installationRequest, _ io.Reader, _ io.Writer) error {
			called = true
			if len(r.args) != 1 || r.args[0] != path || r.text("step") != "build" || !r.enabled("default-branch-only") {
				t.Fatal("printed command changed its grant selectors")
			}
			return nil
		}
		args := []string{"secret", "put", "--repo", "origin/team/widget", "--file", ".oberth/build.yaml", "--step", "build", "--default-branch-only", "--", path}
		if code := app.run(t.Context(), args); code != 0 || !called || diagnostic.Len() != 0 {
			t.Fatal("literal path command failed", code, diagnostic.String())
		}
	}
}

func TestAccessListUnknownPresenceDetailAndJSON(t *testing.T) {
	for _, flags := range [][]string{{"--detail"}, {"-o", "json"}} {
		grant := apicontract.Grant{ID: "store_path:grant", Status: "approved", Path: "registry/key",
			Presence: []apicontract.Check{{Name: "step-account", State: "unknown", Reason: "Secret presence check failed."}}}
		b := fake.Bindings()
		b.AccessList.Handler = &fake.Handler[apicontract.AccessListArgs, apicontract.GrantPage]{Value: apicontract.GrantPage{Grants: []apicontract.Grant{grant}}}
		app, out, diagnostic := fixture(t, b)
		if code := app.run(t.Context(), append([]string{"access", "list"}, flags...)); code != 0 || diagnostic.Len() != 0 {
			t.Fatal("unknown presence failed the CLI", code, diagnostic.String())
		}
		for _, want := range []string{"unknown", "step-account", "Secret presence check failed."} {
			if !strings.Contains(out.String(), want) {
				t.Fatal("unknown presence detail missing", want, out.String())
			}
		}
		if flags[0] == "-o" {
			checkUnknownPresenceJSON(t, out.String())
			var page apicontract.GrantPage
			if err := json.Unmarshal(out.Bytes(), &page); err != nil || len(page.Grants) != 1 || page.Grants[0].Presence[0] != grant.Presence[0] {
				t.Fatal("JSON presence shape changed", out.String(), err)
			}
		}
		if strings.Contains(out.String(), "secretstore check") {
			t.Fatal("list prescribed an installation-only command", out.String())
		}
	}
}

func checkUnknownPresenceJSON(t *testing.T, raw string) {
	t.Helper()
	const presence = `"presence":[{"name":"step-account","state":"unknown","reason":"Secret presence check failed."}]`
	if !strings.Contains(raw, presence) {
		t.Fatal("JSON omitted the per-account presence shape", raw)
	}
}
