package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunCountsTodayCoversEveryAuthorizedRepository(t *testing.T) {
	f := setup(t)
	day := at().UTC().Truncate(24 * time.Hour)
	seedTodayCounts(f, day)
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	read := func(query string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/runs/counts?"+query, nil)
		req.Header.Set("Authorization", "Bearer valid")
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, req)
		var result map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != want {
			t.Fatal(w.Code, w.Body.String(), err)
		}
		return result
	}
	window := url.Values{"since": {day.Format(time.RFC3339Nano)}, "until": {day.Add(24 * time.Hour).Format(time.RFC3339Nano)}}
	got := read(window.Encode(), 200)
	assertTodayTotal(t, got, 122)
	if got["failed"] != float64(24) || got["repositories"] != nil || got["server_time"] == nil {
		t.Fatal(got)
	}
	window.Set("by_repo", "true")
	grouped := read(window.Encode(), 200)
	groups, _ := grouped["repositories"].([]any)
	if len(groups) != 2 || strings.Contains(fmt.Sprint(groups), "private/") {
		t.Fatal(grouped)
	}
	window.Set("upstreams", "")
	assertTodayTotal(t, read(window.Encode(), 200), 0)
	window.Set("upstreams", "origin,private")
	who.Actor.Scope = []string{"origin/team/other"}
	f.store.Actors[who.Actor.Fingerprint] = who.Actor
	server = serviceHTTPServer(t, f, apifake.NewAuth(who))
	assertTodayTotal(t, read(window.Encode(), 200), 1)
	assertTodayTotal(t, read("until=0001-01-01T00:00:00Z", 200), 0)
	read("until=invalid", 400)
	read("until=9999-12-31T23:59:59-23:59", 400)
	read("since="+day.Add(time.Hour).Format(time.RFC3339)+"&until="+day.Format(time.RFC3339), 400)
}

func seedTodayCounts(f *fixture, day time.Time) {
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "origin", Name: "team/other", Canonical: "origin/team/other"})
	f.store.native.SeedRepository(stateport.Repository{ID: 3, Upstream: "private", Name: "team/hidden", Canonical: "private/team/hidden"})
	statuses := []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled}
	for i := range 121 {
		r := stateport.Run{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%032x", i+1), Repo: repository, Status: statuses[i%len(statuses)], CreatedAt: day.Add(time.Hour)}}
		if i == 120 {
			r.Repo = "origin/team/other"
		}
		f.store.native.SeedRun(r)
	}
	for i, v := range []struct {
		repo string
		at   time.Time
	}{
		{repository, day}, {repository, day.Add(-time.Nanosecond)},
		{repository, day.Add(24 * time.Hour)}, {repository, day.Add(25 * time.Hour)},
		{"private/team/hidden", day.Add(time.Hour)},
	} {
		f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: fmt.Sprintf("%032x", i+1000), Repo: v.repo, Status: stepmodel.RunCancelled, CreatedAt: v.at}})
	}
}

func assertTodayTotal(t *testing.T, got map[string]any, want int) {
	t.Helper()
	if got["total"] != float64(want) {
		t.Fatal("whole-window total", got, want)
	}
}
