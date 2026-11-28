package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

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
