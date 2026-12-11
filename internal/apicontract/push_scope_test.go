package apicontract_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
)

func TestPushOnlyScopeRequiresOneExactRepository(t *testing.T) {
	for _, scope := range [][]string{{":push"}, {":push", "*"}, {":push", "origin"}, {":push", ":push"}, {":push", "origin/team/widget", "other/team/widget"}, {":push", "origin/team/*"}, {":push", "origin/team/widget.git"}} {
		_, err := apicontract.ExplicitUplinkScope(scope)
		if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidInput {
			t.Fatalf("broad push scope accepted: %q: %v", scope, err)
		}
	}
	for _, scope := range [][]string{{":push", "origin/team/widget"}, {"origin/team/widget", ":push"}} {
		got, err := apicontract.ExplicitUplinkScope(scope)
		if err != nil || !slices.Equal(got, scope) {
			t.Fatalf("exact push scope refused: %q: %v", scope, err)
		}
	}
	if reponame.ValidateScopeEntry(":push") != nil || reponame.ValidateUpstreamName(":push") == nil {
		t.Fatal("restriction is not distinct from repository grants")
	}
}
