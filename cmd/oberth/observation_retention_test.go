package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestObservationRetentionChartReachesStore(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	files, err := installer.Render(ch, map[string]any{"observations": map[string]any{"retainedPerIdentity": 2}}, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	maps := renderedStatusMaps(t, files)
	cfg, err := decodeConfig([]byte(maps["oberth-server"].Data["server.json"]))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := decodeRuntime(cfg.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	c := testComposition(t)
	c.api.BeginDrain()
	c.settings = settings
	c.config.DatabaseFile = t.TempDir() + "/state.db"
	parts, err := openStorage(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := newLifecycle(t.Context(), parts).stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	now := c.clock.Now()
	for i := range 3 {
		err := c.store.InsertObservation(t.Context(), stateport.ObservationRecord{ID: fmt.Sprint(i), Owner: "busy", Status: "cancelled", Revision: 1, Created: now, Updated: now, Expires: now.Add(time.Hour)})
		if (err == nil) != (i < 2) {
			t.Fatal("rendered retention did not reach store", i, err)
		}
	}
	rows := settingsRows{}
	rows.server(cfg, settings)
	for _, row := range rows.values {
		if row.Name == apicontract.SettingRetainedTasks && row.Value == "2" {
			return
		}
	}
	t.Fatal("effective settings lost retention", rows.values)
}

func TestObservationRetentionRuntimeRejectsInvalidSettings(t *testing.T) {
	for _, value := range []any{nil, 0, -1, 65537, "2", 1.5} {
		var fields map[string]any
		if err := json.Unmarshal(validRuntime(), &fields); err != nil {
			t.Fatal(err)
		}
		fields["retained_observations_per_identity"] = value
		raw, _ := json.Marshal(fields)
		if _, err := decodeRuntime(raw); err == nil {
			t.Fatal("invalid retention accepted", value)
		}
	}
}
