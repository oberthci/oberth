package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestServerWiringReadsLiveSourcePinDecisions(t *testing.T) {
	a, consumer, producer := repositoryKeyFixture(t)
	o := a.owner
	o.settings.SourceTimeoutSeconds = 60
	o.c.config.Public.URL = "https://oberth.ci"
	o.settings.SourcePolicy = []byte(`{"origin/team/one":["origin/team/two"]}`)
	wiring, err := app.New(o.wiringDeps(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := wiring.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	o.wiring = wiring
	change := func(revoke bool) {
		t.Helper()
		_, err := o.c.store.ChangeGrant(t.Context(), stateport.Action{Actor: "operator"}, stateport.GrantChange{Kind: stateport.GrantSourcePin, Repository: consumer.Canonical, Path: producer.Canonical, Revoke: revoke})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, revoke := range []bool{false, true, false} {
		change(revoke)
		policy, err := wiring.CurrentSourcePolicy(t.Context(), []string{consumer.Canonical})
		if err != nil || policy.Allows(consumer.Canonical, producer.Canonical) == revoke {
			t.Fatal("server wiring did not read current source policy", policy, err)
		}
		expected := "1"
		if revoke {
			expected = "0"
		}
		assertLiveSourcePinCount(t, a, expected)
	}
}

func assertLiveSourcePinCount(t *testing.T, a serverAdministration, expected string) {
	t.Helper()
	rows := a.effectiveSettings(t.Context(), nil, nil)
	found := false
	for _, row := range rows {
		if row.Name == apicontract.SettingSourcePins && row.Source != "" {
			t.Error("live pin count claimed installer origin", row)
		}
		if row.Name == apicontract.SettingSourcePins && row.Value == expected {
			found = true
		}
	}
	if !found {
		t.Fatal("status did not read current source pin count", rows)
	}
}
