package client

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestInstallationDelegationsUseHTTPGrantKinds(t *testing.T) {
	b := fake.Bindings()
	handler := &fake.Handler[apicontract.AccessListArgs, apicontract.GrantPage]{Value: apicontract.GrantPage{Grants: []apicontract.Grant{
		{Repo: "origin/team/a", Path: "bot", Status: "approved"},
		{Repo: "origin/team/b", Path: "old-bot", Status: "revoked"},
	}}}
	b.AccessList.Handler = handler
	remote := installationRemote(t, b)
	grants, err := remote.InstallationDelegations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	inputs, _, calls := handler.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[0] != (apicontract.AccessListArgs{Kind: "release-rerun"}) || inputs[1] != (apicontract.AccessListArgs{Kind: "release-identity"}) {
		t.Fatal("wrong delegation query", inputs, calls)
	}
	want := []stateport.GrantChange{
		{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/a", Path: "bot"},
		{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/b", Path: "old-bot", Revoke: true},
		{Kind: stateport.GrantReleaseIdentity, Repository: "origin/team/a", Path: "bot"},
		{Kind: stateport.GrantReleaseIdentity, Repository: "origin/team/b", Path: "old-bot", Revoke: true},
	}
	if !reflect.DeepEqual(grants, want) {
		t.Fatal("lost delegation facts", grants)
	}
}

func TestInstallationDelegationsRefuseUnknownGrantState(t *testing.T) {
	b := fake.Bindings()
	b.AccessList.Handler = &fake.Handler[apicontract.AccessListArgs, apicontract.GrantPage]{Value: apicontract.GrantPage{Grants: []apicontract.Grant{{Repo: "origin/team/a", Path: "bot", Status: "unknown"}}}}
	if _, err := installationRemote(t, b).InstallationDelegations(t.Context()); err == nil {
		t.Fatal("unknown grant treated as compatible")
	}
}
