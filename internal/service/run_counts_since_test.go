package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunCountsSinceGroupsIntersectScopeBeforePaging(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	now := r.CreatedAt
	r.FinishedAt = &now
	f.store.native.SeedRun(r)
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "private", Name: "team/hidden", Canonical: "private/team/hidden"})
	for i := 1; i <= 121; i++ {
		r.ID = fmt.Sprintf("%032x", i)
		r.Repo = repository
		r.CreatedAt = now
		r.StartedAt = nil
		if i == 121 {
			r.CreatedAt = now.Add(-48 * time.Hour)
		}
		r.FinishedAt = new(r.CreatedAt)
		f.store.native.SeedRun(r)
	}
	r.ID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	r.Repo = "private/team/hidden"
	r.CreatedAt = now
	f.store.native.SeedRun(r)
	who := workerCaller()
	who.CredentialID = "test-credential"
	for i, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning} {
		r.ID = fmt.Sprintf("abcdabcd%024d", i)
		r.Repo = repository
		r.Status = status
		r.FinishedAt = nil
		f.store.native.SeedRun(r)
	}
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	read := func(path string) (int, string) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer valid")
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	code, body := read("/api/runs?view=running&limit=100")
	assertRunningCounts(t, code, body)
	since := now.Add(-24 * time.Hour).Format(time.RFC3339)
	code, body = read("/api/runs/counts?by_repo=true&since=" + since + "&upstreams=origin,private")
	assertWindowCounts(t, code, body)
	code, body = read("/api/runs?view=failed-today&since=" + since + "&limit=1")
	assertFailedTodayPage(t, code, body, 121)
	code, body = read("/api/runs/counts?since=invalid")
	if code != 400 {
		t.Fatal(code, body)
	}
	code, body = read("/api/runs/counts")
	if code != 200 || strings.Contains(body, "repositories") || strings.Contains(body, "server_time") || strings.Contains(body, "total") {
		t.Fatal("legacy response changed", code, body)
	}
}

func TestHeldCountsUseCurrentCycleMembershipWithinScope(t *testing.T) {
	f := heldFixture(t)
	q := openFixtureCycle(t, f, runID)
	activeCall, activeErr := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: "running"})
	active, activeErr := execute(t.Context(), activeCall, activeErr)
	if activeErr != nil || len(active.Runs) != 0 {
		t.Fatal("held run is not executing", active, activeErr)
	}
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
	counts, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	assertHeldCounts(t, counts, 1)
	f.holds.setLive(runID, nil)
	closeFixtureCycle(t, f, q)
	call, err = f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
	counts, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	assertHeldCounts(t, counts, 0)
}

func assertFailedTodayPage(t *testing.T, code int, body string, want int) {
	t.Helper()
	var page apicontract.RunPage
	if code != 200 || json.Unmarshal([]byte(body), &page) != nil || page.Total != want || len(page.Runs) != 1 || strings.Contains(body, "private/team/hidden") {
		t.Fatal(code, body)
	}
}

func assertWindowCounts(t *testing.T, code int, body string) {
	t.Helper()
	var got struct {
		Failed       int `json:"failed"`
		Repositories []struct {
			Repo   string         `json:"repo"`
			Counts map[string]int `json:"counts"`
		} `json:"repositories"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != 200 || got.Failed != 121 || len(got.Repositories) != 1 || got.Repositories[0].Repo != repository || got.Repositories[0].Counts["failed"] != 121 {
		t.Fatal(code, body, err)
	}
}

func assertHeldCounts(t *testing.T, counts apicontract.RunCounts, want int) {
	t.Helper()
	if counts.Held == nil || *counts.Held != want {
		t.Fatal(counts)
	}
	if counts.Repositories == nil {
		t.Fatal(counts)
	}
	if len(*counts.Repositories) != want {
		t.Fatal(counts)
	}
	if want > 0 && (*counts.Repositories)[0].Repo != repository {
		t.Fatal(counts)
	}
}

func assertRunningCounts(t *testing.T, code int, body string) {
	t.Helper()
	var active struct {
		Runs []struct {
			Status string `json:"status"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(body), &active); err != nil || code != 200 || len(active.Runs) != 2 {
		t.Fatal("Running must include queued/running only", code, body, err)
	}
}
