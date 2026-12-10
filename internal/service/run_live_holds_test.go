package service_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	for _, phase := range []string{"notice", "picked up", "released"} {
		want := 1
		if phase == "picked up" {
			openFixtureCycle(t, f, runID)
		}
		if phase == "released" {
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
