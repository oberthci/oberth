//go:build linux

package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestComposedSecretRotationCannotDropCondition(t *testing.T) {
	f := composeFixtureFromCopy(t, composeBinary(t))
	f.secretBackend(t)
	f.prepareSecretCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.putConditionalFixtures(t)
	app, _, diagnostic := f.revokeApplication(t)
	app.in = strings.NewReader("rotated-condition-value")
	args := []string{"secret", "put", "registry/key", "--repo", gittest.Repository, "--file", ".oberth/build.yaml", "--step", "build"}
	if code := app.run(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), "condition would change") || !strings.Contains(diagnostic.String(), "oberth access allow") {
		t.Fatal("plain secret rotation silently removed condition", code, diagnostic.String())
	}
	app, _, diagnostic = f.revokeApplication(t)
	app.in = strings.NewReader("rotated-condition-value")
	if code := app.run(t.Context(), append(args, "--default-branch-only")); code != 0 {
		t.Fatal("explicit conditioned rotation failed", code, diagnostic.String())
	}
	var page apicontract.GrantPage
	if err := f.administratorClient(t).Invoke(t.Context(), "access_list", apicontract.AccessListArgs{Repo: gittest.Repository}, &page); err != nil {
		t.Fatal(err)
	}
	for _, grant := range page.Grants {
		if grant.Path == "registry/key" {
			if !grant.DefaultBranchOnly {
				t.Fatal("rotation dropped the condition")
			}
			return
		}
	}
	t.Fatal("rotation removed the grant")
}
