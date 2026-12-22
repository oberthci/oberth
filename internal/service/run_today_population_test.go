package service_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestStatusMidnightPopulation(t *testing.T) {
	f := setup(t)
	day := f.c.Now().UTC().Truncate(24 * time.Hour)
	for i, status := range []stepmodel.RunStatus{"failed", "failed", "passed", "cancelled", "running", "queued"} {
		row := f.seed(status)
		if i < 5 {
			row.ID = fmt.Sprintf("%032x", i+1)
		}
		row.CreatedAt = day.Add(-time.Hour)
		row.FinishedAt = nil
		switch i {
		case 0, 2, 3:
			row.FinishedAt = new(day)
		case 1:
			row.FinishedAt = new(day.Add(-time.Nanosecond))
		}
		f.store.native.SeedRun(row)
	}
	who := workerCaller()
	who.CredentialID = "test-credential"
	handler := serviceHTTPServer(t, f, apifake.NewAuth(who)).Handler()
	var daily, history apicontract.RunPage
	query := "/api/runs?limit=1&since=" + day.Format(time.RFC3339) + "&view="
	readRunJSON(t, handler, query+"failed-today", &daily)
	checkStatusDayPopulation(t, daily)
	readRunJSON(t, handler, query+"all", &history)
	if history.Total != 0 {
		t.Fatal("history since must retain creation semantics", history)
	}
}

func checkStatusDayPopulation(t *testing.T, daily apicontract.RunPage) {
	t.Helper()
	raw, _ := json.Marshal(daily.Counts)
	var count struct {
		Today *int `json:"today"`
	}
	if err := json.Unmarshal(raw, &count); err != nil {
		t.Fatal(err)
	}
	if count.Today == nil || *count.Today != 5 || daily.Total != 1 || daily.Counts.Views["failed-today"] != 1 || len(daily.Runs) != 1 || daily.Runs[0].ID != fmt.Sprintf("%032x", 1) {
		t.Fatalf("daily population and failed link: counts=%s page=%+v", raw, daily)
	}
}
