package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestAccessAllowDefaultBranchOnlyFlagAndDisplay(t *testing.T) {
	for _, args := range [][]string{
		{"--default-branch-only", "origin/team/widget", ".oberth/build.yaml", "build", "ci/private"},
		{"origin/team/widget", ".oberth/build.yaml", "build", "ci/private", "--default-branch-only"},
	} {
		q, err := grantRequest(args)
		if err != nil || !q.DefaultBranchOnly || q.Step != "build" || q.Secret != "ci/private" {
			t.Fatal("condition flag changed selectors", q, err)
		}
	}
	q, err := grantRequest([]string{"--default-branch-only=false", "origin/team/widget", ".oberth/build.yaml", "build", "ci/private"})
	if err != nil || q.DefaultBranchOnly {
		t.Fatal("false condition was not parsed", q, err)
	}
	var out bytes.Buffer
	a := application{out: &out}
	raw, err := json.Marshal(apicontract.GrantPage{Grants: []apicontract.Grant{{Repo: q.Repo, DefaultBranchOnly: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.render(raw, false, commonOptions{}); err != nil || !strings.Contains(out.String(), "default branch only: true") {
		t.Fatal("condition is missing from access list", out.String(), err)
	}
}

func TestSecretPutDefaultBranchOnlyCondition(t *testing.T) {
	bindings := fake.Bindings()
	allow := &fake.Handler[apicontract.AccessAllowArgs, apicontract.Grant]{Value: apicontract.Grant{Status: "approved", DefaultBranchOnly: true}}
	write := &fake.Handler[apicontract.SecretPutArgs, apicontract.Receipt]{Value: apicontract.Receipt{ID: "registry/key", State: "stored"}}
	bindings.AccessAllow.Handler, bindings.SecretPut.Handler = allow, write
	a, out, diagnostic := fixture(t, bindings)
	a.in = strings.NewReader("conditional-value-canary")
	args := []string{"secret", "put", "registry/key", "--repo", "origin/team/widget", "--file", ".oberth/build.yaml", "--step", "build", "--default-branch-only"}
	if code := a.run(t.Context(), args); code != 0 {
		t.Fatal("conditional secret put failed", diagnostic.String())
	}
	inputs, _, calls := allow.Observed()
	if calls != 1 || len(inputs) != 1 || !inputs[0].DefaultBranchOnly {
		t.Fatal("secret put lost the grant condition", inputs, calls)
	}
	_, _, writes := write.Observed()
	if writes != 1 || strings.Contains(out.String()+diagnostic.String(), "conditional-value-canary") {
		t.Fatal("conditional secret write failed or exposed input", writes)
	}
}

func TestAccessAllowDefaultBranchFlagCannotBeRepeated(t *testing.T) {
	args := []string{"origin/team/widget", ".oberth/build.yaml", "build", "ci/private", "--default-branch-only", "--default-branch-only=false"}
	if _, err := grantRequest(args); err == nil {
		t.Fatal("duplicate conditional grant flag was accepted")
	}
}

func TestAccessRevokeRejectsConditionFlag(t *testing.T) {
	a, _, diagnostic := fixture(t, fake.Bindings())
	args := []string{"access", "revoke", "origin/team/widget", "--workflow", ".oberth/build.yaml", "--step", "build", "--secret", "ci/private", "--default-branch-only"}
	if code := a.run(t.Context(), args); code != 2 || !strings.Contains(diagnostic.String(), "default-branch-only") {
		t.Fatal("revoke accepted a condition flag with no effect", code, diagnostic.String())
	}
}

func TestReleaseDelegationGrantSelectors(t *testing.T) {
	for _, kind := range []string{"release-rerun", "release-identity"} {
		q, err := grantRequest([]string{"--kind", kind, "--repo", "origin/team/repo", "--identity", "coordinator"})
		if err != nil || q.Kind != kind || q.Identity != "coordinator" || q.Repo != "origin/team/repo" {
			t.Fatal(q, err)
		}
		if _, err = grantRequest([]string{"--kind", kind, "--repo", "origin/team/repo", "--identity", "coordinator", "--step", "publish"}); err == nil {
			t.Fatal("delegation accepted workflow selectors")
		}
	}
}
