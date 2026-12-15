package service_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnpickedHoldReadsAgree(t *testing.T) {
	f := heldFixture(t)
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	var pickup stateport.HoldAction
	for _, phase := range []string{"notice", "picked up", "closed live", "ended"} {
		want := 1
		if phase == "picked up" {
			pickup = openFixtureCycle(t, f, runID)
		}
		if phase == "closed live" {
			closeFixtureCycle(t, f, pickup)
		}
		if phase == "ended" {
			f.holds.setLive(runID, nil)
			want = 0
		}
		t.Run(phase, func(t *testing.T) { assertHeldReadsAgree(t, f, server.Handler(), want) })
	}
	// No pickup is needed for repository scoping, either.
	f.holds.setLive(runID, []model.LiveHold{fixtureHold(runID)})
	var counts apicontract.RunCounts
	readRunJSON(t, server.Handler(), "/api/runs/counts?by_repo=true&held=true&upstreams=private", &counts)
	assertHeldCounts(t, counts, 0)
}

func readRunJSON(t *testing.T, handler http.Handler, path string, out any) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

func assertHeldReadsAgree(t *testing.T, f *fixture, handler http.Handler, want int) {
	t.Helper()
	cli, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: true})
	if err != nil || len(cli.Runs) != want {
		t.Fatal("CLI held list", cli, err)
	}
	for _, path := range []string{"/api/runs?held=true", "/api/runs?view=held"} {
		var page apicontract.RunPage
		readRunJSON(t, handler, path, &page)
		if len(page.Runs) != want || want == 1 && page.Runs[0].ID != runID {
			t.Fatalf("%s: %+v", path, page)
		}
	}
	var counts apicontract.RunCounts
	readRunJSON(t, handler, "/api/runs/counts?by_repo=true&held=true", &counts)
	assertHeldCounts(t, counts, want)
	if counts.Total == nil || *counts.Total != want {
		t.Fatal(counts)
	}
	assertRunningReadAgrees(t, handler, counts, 1-want)
}

func assertRunningReadAgrees(t *testing.T, handler http.Handler, held apicontract.RunCounts, want int) {
	t.Helper()
	var all apicontract.RunCounts
	var running apicontract.RunPage
	readRunJSON(t, handler, "/api/runs/counts?by_repo=true", &all)
	readRunJSON(t, handler, "/api/runs?view=running", &running)
	if all.Views == nil || held.Repositories == nil || !reflect.DeepEqual((*all.Views)["held"], *held.Repositories) {
		t.Fatalf("bundled Held counts differ from the live view: %+v / %+v", all.Views, held.Repositories)
	}
	count := all.Queued + all.Running - held.Queued - held.Running
	if count != want || len(running.Runs) != want {
		t.Fatalf("Running count/list=%d/%d want=%d", count, len(running.Runs), want)
	}
	if want == 1 && running.Runs[0].ID != runID {
		t.Fatal(running)
	}
}

func TestLiveHoldViewsPreserveFiltersAndPagination(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	seedFilterRuns(f, r)
	private := r.Clone()
	private.ID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	private.Repo = "private/team/hidden"
	private.Sequence = 20
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "private", Name: "team/hidden", Canonical: private.Repo})
	f.store.native.SeedRun(private)
	f.holds.setLive(private.ID, []model.LiveHold{fixtureHold(private.ID)})
	var cursor string
	for _, id := range []string{fmt.Sprintf("abcdef%026x", 6), runID, fmt.Sprintf("abcdef%026x", 1)} {
		call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: "held", RefGlob: "refs/heads/*", Ref: "refs/heads/topic", Own: true, Status: string(stepmodel.RunRunning), Limit: 1, Before: cursor})
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Runs) != 1 || page.Runs[0].ID != id {
			t.Fatal(page, err)
		}
		cursor = page.NextCursor
	}
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true, Ref: "refs/heads/topic"})
	counts, err := execute(t.Context(), call, err)
	if err != nil || counts.Held == nil || *counts.Held != 5 || counts.Repositories == nil || len(*counts.Repositories) != 1 {
		t.Fatal("count filters/scope", counts, err)
	}
}

func TestRunningLiveFilterKeepsSummaryProjection(t *testing.T) {
	f := heldFixture(t)
	f.holds.setLive(runID, nil)
	call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: "running"})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	if len(page.Runs[0].Steps) != 0 || page.Runs[0].NextStepOffset != nil {
		t.Fatal("Running list must retain its summary-only projection", page)
	}
}

func TestRunningAndHeldFiltersIntersect(t *testing.T) {
	f := heldFixture(t)
	call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: "running", Held: true})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Runs) != 0 {
		t.Fatal("a run cannot be both Running and Held", page, err)
	}
}

func TestRunningLiveFilterPagesAfterHeldCandidates(t *testing.T) {
	f := heldFixture(t)
	seedRunningPageCandidates(t, f)
	var cursor string
	for index, id := range []string{fmt.Sprintf("%032x", 2), fmt.Sprintf("%032x", 1), ""} {
		call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{View: "running", Ref: "refs/heads/topic", RefGlob: "refs/heads/*", Own: true, Status: "running", Limit: 1, Before: cursor})
		page, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		if id == "" {
			if len(page.Runs) != 0 || page.NextCursor != "" {
				t.Fatal(page)
			}
			continue
		}
		if len(page.Runs) != 1 || page.Runs[0].ID != id {
			t.Fatal("Running pagination lost its live filter or scope", page, id)
		}
		expected := ""
		if index == 0 {
			expected = id
		}
		if page.NextCursor != expected {
			t.Fatalf("next_cursor=%q want %q", page.NextCursor, expected)
		}
		// Ask for the explicit empty page too, even though the last cursor is empty.
		cursor = page.Runs[0].ID
	}
}

func seedRunningPageCandidates(t *testing.T, f *fixture) {
	t.Helper()
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= stateport.RunPageLimit+3; i++ {
		row := r.Clone()
		row.ID = fmt.Sprintf("%032x", i)
		row.Sequence = int64(i + 10)
		f.store.native.SeedRun(row)
		if i > 2 {
			f.holds.setLive(row.ID, []model.LiveHold{fixtureHold(row.ID)})
		}
	}
	r.ID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	r.Repo = "private/team/hidden"
	r.RepositoryID = 2
	r.Sequence = 1000
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "private", Name: "team/hidden", Canonical: r.Repo})
	f.store.native.SeedRun(r)
}
