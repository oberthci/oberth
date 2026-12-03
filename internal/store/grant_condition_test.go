package store

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestGrantConditionRoundTripAndAudit(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r := atomicRepository(t, s)
	g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: r.Canonical, File: ".oberth/build.yaml", Step: "build", Path: "ci/private", DefaultBranchOnly: true}
	_, err := s.ChangeGrant(t.Context(), stateport.Action{Actor: "administrator"}, g, nil)
	requireOK(t, err)
	snapshot, err := s.Grants(t.Context(), []string{r.Canonical})
	requireOK(t, err)
	if len(snapshot.Grants) != 1 || !snapshot.Grants[0].DefaultBranchOnly || snapshot.Grants[0].Path != g.Path {
		t.Fatal("stored grant lost condition", snapshot)
	}
	rows, err := s.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "authority.changed", Limit: 10})
	requireOK(t, err)
	if len(rows) != 1 {
		t.Fatal("missing grant audit", rows)
	}
	var details struct {
		Grant stateport.GrantChange `json:"grant"`
	}
	if err := json.Unmarshal([]byte(rows[0].Details), &details); err != nil || !details.Grant.DefaultBranchOnly {
		t.Fatal("audit lost condition", err)
	}
	g.Revoke = true
	_, err = s.ChangeGrant(t.Context(), stateport.Action{Actor: "administrator"}, g, nil)
	requireOK(t, err)
	snapshot, err = s.Grants(t.Context(), []string{r.Canonical})
	requireOK(t, err)
	if len(snapshot.Grants) != 1 || !snapshot.Grants[0].Revoke {
		t.Fatal("condition prevented exact revocation", snapshot)
	}
}
