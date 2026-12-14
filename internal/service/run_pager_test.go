package service_test

import (
	"fmt"
	"net/url"
	"reflect"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunPagerRoundTripAndScope(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			t.Parallel()
			for _, latest := range []bool{false, true} {
				t.Run(fmt.Sprint(latest), func(t *testing.T) {
					t.Parallel()
					p := seedRunPager(t, real, latest)
					checkRunPager(t, p.f, latest)
				})
			}
		})
	}
}

func TestLiveRunPagerRoundTrip(t *testing.T) {
	for _, view := range []string{"held", "running"} {
		t.Run(view, func(t *testing.T) {
			checkLiveRunPager(t, view)
		})
	}
}

func TestRunPagerRejectsHiddenOrConflictingCursors(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.ID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	r.Repo = "private/team/widget"
	r.Sequence = 100
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "private", Name: "team/widget", Canonical: r.Repo})
	f.store.native.SeedRun(r)
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	for _, path := range []string{"/api/runs?after=" + r.ID, "/api/runs?view=held&after=" + r.ID, "/api/runs?view=running&after=" + r.ID} {
		response := scopedHTTPRequest(server, "GET", path, "")
		if response.Code != 404 {
			t.Fatalf("hidden cursor %s: %d %s", path, response.Code, response.Body.String())
		}
	}
	for _, q := range []apicontract.RunListArgs{{After: "bad"}, {After: runID, Before: runID}} {
		if _, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), q); err == nil {
			t.Fatal("invalid cursor accepted", q)
		}
	}
}

func seedRunPager(t *testing.T, real, latest bool) *peopleFixture {
	t.Helper()
	p := people(t)
	f := p.f
	if real {
		f.c.Runs = p.state
		f.c.Catalog = p.state
		f.restart(t)
	}
	for i := 1; i <= 6; i++ {
		id := fmt.Sprintf("%032x", i)
		if real {
			b := batch(t)
			b.ReceiveID = id
			r := &b.Runs[0]
			r.Request.ReceiveID = id
			if latest {
				r.Request.Ref = fmt.Sprintf("refs/heads/page-%d", i)
			}
			r.Prepared = landedAdmission(t, id, r.Request)
			r.Events[0].Event.RunID, r.Events[0].Dedupe = id, id
			if _, err := p.state.AcceptBatch(t.Context(), b); err != nil {
				t.Fatal(err)
			}
		} else {
			r := f.seed(stepmodel.RunQueued)
			r.ID = id
			r.Sequence = int64(i)
			if latest {
				r.Ref = fmt.Sprintf("refs/heads/page-%d", i)
			}
			f.store.native.SeedRun(r)
		}
	}
	if !real { // seed() also writes its template; keep it outside this ref selection.
		r, _ := f.store.native.Run(t.Context(), runID)
		r.Ref = "refs/heads/elsewhere"
		f.store.native.SeedRun(r)
	}

	return p
}

func checkRunPager(t *testing.T, f *fixture, latest bool) {
	t.Helper()
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	base := "/api/runs?limit=2&repo=" + url.QueryEscape(repository) + "&ref=refs%2Fheads%2Ftopic"
	if latest {
		base = "/api/runs?limit=2&repo=" + url.QueryEscape(repository) + "&ref_glob=refs%2Fheads%2Fpage-*&latest=true"
	}
	var first, second, back, last apicontract.RunPage
	readRunJSON(t, server.Handler(), base, &first)
	assertRunPagePosition(t, first, 0, 6)
	if first.NextAfter != "" || first.NextCursor == "" {
		t.Fatal(first)
	}
	readRunJSON(t, server.Handler(), base+"&before="+first.NextCursor, &second)
	assertRunPagePosition(t, second, 2, 6)
	if second.NextAfter == "" {
		t.Fatal(second)
	}
	readRunJSON(t, server.Handler(), base+"&after="+second.NextAfter, &back)
	if !reflect.DeepEqual(first.Runs, back.Runs) || back.Offset != 0 || back.NextAfter != "" {
		t.Fatalf("newer page: %+v want %+v", back, first)
	}
	readRunJSON(t, server.Handler(), base+"&before="+second.NextCursor, &last)
	assertRunPagePosition(t, last, 4, 6)
	if last.NextCursor != "" || last.NextAfter == "" {
		t.Fatal(last)
	}
	readRunJSON(t, server.Handler(), base+"&after="+last.NextAfter, &back)
	if back.Offset != 2 || !reflect.DeepEqual(second.Runs, back.Runs) {
		t.Fatalf("nearest newer page: %+v want %+v", back, second)
	}

}

func assertRunPagePosition(t *testing.T, page apicontract.RunPage, offset, total int) {
	t.Helper()
	if page.Offset != offset || page.Total != total || len(page.Runs) != 2 {
		t.Fatalf("page position: %+v want %d/%d", page, offset, total)
	}
}

func checkLiveRunPager(t *testing.T, view string) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		row := r.Clone()
		row.ID = fmt.Sprintf("%032x", i)
		row.Sequence = int64(i + 10)
		f.store.native.SeedRun(row)
		if view == "held" {
			f.holds.setLive(row.ID, []model.LiveHold{fixtureHold(row.ID)})
		}
	}
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	base := "/api/runs?view=" + view + "&limit=2"
	var first, second, third, back apicontract.RunPage
	readRunJSON(t, server.Handler(), base, &first)
	total := 7
	if view == "held" {
		total = 8
	}
	if first.Total != total || first.Offset != 0 || len(first.Runs) != 2 {
		t.Fatal(first)
	}
	readRunJSON(t, server.Handler(), base+"&before="+first.NextCursor, &second)
	readRunJSON(t, server.Handler(), base+"&before="+second.NextCursor, &third)
	readRunJSON(t, server.Handler(), base+"&after="+third.NextAfter, &back)
	if back.Offset != 2 || back.Total != total || !reflect.DeepEqual(back.Runs, second.Runs) {
		t.Fatalf("newer page %+v want %+v", back, second)
	}
}
