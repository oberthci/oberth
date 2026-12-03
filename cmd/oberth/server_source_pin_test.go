package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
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
		_, err := o.c.store.ChangeGrant(t.Context(), stateport.Action{Actor: "operator"}, stateport.GrantChange{Kind: stateport.GrantSourcePin, Repository: consumer.Canonical, Path: producer.Canonical, Revoke: revoke}, nil)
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

func TestServerServiceValidatesBootstrapSourcePolicy(t *testing.T) {
	a, consumer, _ := repositoryKeyFixture(t)
	o := a.owner
	now := func() time.Time { return time.Unix(2000000000, 0) }
	cert, key := authority(t, now())
	o.c.identity = &serverIdentity{certBytes: cert, keyBytes: key}
	o.c.clock.Now = now
	o.c.config.Protocol = stateport.DefaultProtocol()
	o.c.config.Public.URL = "https://oberth.ci"
	o.settings.SourcePolicy = []byte(`{}`)
	part, err := o.servicePart(t.Context())
	if err != nil {
		t.Fatal("valid service composition refused", err)
	}
	if err := part.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	producers := make([]string, workflowpolicy.MaxSourceProducers+1)
	for i := range producers {
		producers[i] = fmt.Sprintf("origin/team/source%d", i)
	}
	o.settings.SourcePolicy, err = json.Marshal(workflowpolicy.SourcePolicy{consumer.Canonical: producers})
	if err != nil {
		t.Fatal(err)
	}
	part, err = o.servicePart(t.Context())
	if err == nil {
		_ = part.Close(t.Context())
		t.Fatal("server service ignored bootstrap source policy")
	}
}
