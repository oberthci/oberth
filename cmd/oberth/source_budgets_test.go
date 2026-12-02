package main

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestRuntimeSourceTupleReachesStatusAndRejectsExplicitZero(t *testing.T) {
	for _, b := range []*sourcedelivery.Settings{nil, {}, {ConcurrentRuns: 30}, {ConcurrentRuns: 101}} {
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
		want := "exports=1 archives=2 transfers=2 auth=32 workflow_waiters=16"
		if b != nil {
			want = "exports=2 archives=4 transfers=4 auth=34 workflow_waiters=16"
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
			return
		}
	}
	t.Fatal("effective tuple missing from status", rows.values)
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
