package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/runtimeconfig"
)

func TestSourcePartsRefuseInvalidSizing(t *testing.T) {
	for name, start := range map[string]func(*serverOwners, context.Context) (Part, error){
		"cache": (*serverOwners).cachePart, "source": (*serverOwners).sourcePart,
	} {
		t.Run(name, func(t *testing.T) {
			c := testComposition(t)
			c.config.DatabaseFile = t.TempDir() + "/state.db"
			c.hostKey = observationSigner(t)
			o := &serverOwners{c: c, settings: serverRuntime{SourceDelivery: &runtimeconfig.Capacity{ConcurrentRuns: 101}}}
			_, err := start(o, t.Context())
			if err == nil || !strings.Contains(err.Error(), "source runs must be between 1 and 100") {
				t.Fatal("startup did not propagate sizing refusal", err)
			}
			if c.source != nil || c.ssh != nil || o.cache != nil {
				t.Fatal("invalid sizing partially started source delivery")
			}
		})
	}
}

func TestRuntimeSourceTupleReachesStatusAndRejectsExplicitZero(t *testing.T) {
	for _, b := range []*runtimeconfig.Capacity{nil, {}, {ConcurrentRuns: 30}, {ConcurrentRuns: 101}} {
		var fields map[string]any
		if err := json.Unmarshal(validRuntime(), &fields); err != nil {
			t.Fatal(err)
		}
		if b != nil {
			fields["source_delivery"] = b
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		r, err := decodeRuntime(raw)
		if b != nil && (b.ConcurrentRuns == 0 || b.ConcurrentRuns > 100) {
			if err == nil {
				t.Fatal("explicit zero accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		want := "concurrent_runs=4 exports=1 archives=3 transfers=2 auth=32 workflow_waiters=16"
		if b != nil {
			want = "concurrent_runs=30 exports=2 archives=6 transfers=4 auth=34 workflow_waiters=16"
		}
		checkSourceStatusSetting(t, r, want)
	}
}

func checkSourceStatusSetting(t *testing.T, r serverRuntime, want string) {
	t.Helper()
	rows := settingsRows{}
	rows.server(serverConfig{}, r)
	for _, row := range rows.values {
		if row.Name == "source delivery" {
			if row.Value != want {
				t.Fatal("effective source tuple differs", row.Value, want)
			}
		}
	}
	wantAgents := "agents=4 tasks/identity=64 retained=4096 waits/shared=256 streams/shared=256 floor/identity=4"
	if r.SourceDelivery != nil {
		wantAgents = "agents=30 tasks/identity=64 retained=30720 waits/shared=256 streams/shared=256 floor/identity=4"
	}
	foundSource, foundAgents := false, false
	for _, row := range rows.values {
		if row.Name == "source delivery" {
			foundSource = true
		}
		if row.Name == "agent observation" {
			foundAgents = row.Value == wantAgents
		}
	}
	if !foundSource || !foundAgents {
		t.Fatal("effective tuples missing or inconsistent", rows.values)
	}
}

func TestRuntimeSourceSizingRejectsConflictingLimits(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"concurrent_runs":0}`, `{"concurrent_runs":101}`, `{"concurrent_runs":30,"transfers":1}`, `{"exports":1,"archives":2,"transfers":2,"auth":32,"workflow_waiters":16}`} {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(validRuntime(), &fields); err != nil {
			t.Fatal(err)
		}
		fields["source_delivery"] = json.RawMessage(raw)
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = decodeRuntime(data); err == nil {
			t.Fatal("conflicting source sizing accepted", raw)
		}
	}
}
