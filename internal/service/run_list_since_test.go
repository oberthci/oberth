package service_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunListSincePagesByCreation(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	cutoff := r.CreatedAt.Add(-2 * time.Hour)
	r.FinishedAt = new(r.CreatedAt)
	r.CreatedAt = cutoff.Add(-time.Hour)
	f.store.native.SeedRun(r)
	for i := 1; i <= 2; i++ {
		r.ID = fmt.Sprintf("%032x", i)
		r.CreatedAt = cutoff.Add(time.Duration(i-1) * time.Hour)
		f.store.native.SeedRun(r)
	}
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	base := "/api/runs?repo=" + repository + "&limit=1"
	var unfiltered, past, future apicontract.RunPage
	readRunJSON(t, server.Handler(), base+"&since="+cutoff.Add(3*time.Hour).Format(time.RFC3339), &future)
	if len(future.Runs) != 0 || future.Total != 0 || future.NextCursor != "" {
		t.Fatalf("future since returned runs: %+v", future)
	}
	readRunJSON(t, server.Handler(), base, &unfiltered)
	readRunJSON(t, server.Handler(), base+"&since="+cutoff.Add(-2*time.Hour).Format(time.RFC3339), &past)
	if !reflect.DeepEqual(unfiltered, past) || unfiltered.Total != 3 {
		t.Fatalf("past since changed the page: got %+v, want %+v", past, unfiltered)
	}
	checkSinceRunPages(t, server, base, cutoff)
}

func checkSinceRunPages(t *testing.T, server *api.Server, base string, cutoff time.Time) {
	t.Helper()
	base += "&since=" + cutoff.Format(time.RFC3339)
	var first, second, back apicontract.RunPage
	readRunJSON(t, server.Handler(), base, &first)
	if first.Total != 2 || len(first.Runs) != 1 || first.Runs[0].ID != fmt.Sprintf("%032x", 2) || first.NextCursor == "" {
		t.Fatalf("first filtered page: %+v", first)
	}
	readRunJSON(t, server.Handler(), base+"&before="+first.NextCursor, &second)
	if second.Total != 2 || len(second.Runs) != 1 || second.Runs[0].ID != fmt.Sprintf("%032x", 1) || second.NextCursor != "" || second.NextAfter == "" {
		t.Fatalf("second filtered page: %+v", second)
	}
	readRunJSON(t, server.Handler(), base+"&after="+second.NextAfter, &back)
	if !reflect.DeepEqual(back, first) {
		t.Fatalf("newer filtered page: got %+v, want %+v", back, first)
	}
}

func TestRunListSinceFiltersLiveViews(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.ID = "00000000000000000000000000000001"
	r.Origin.AssistRequested = false
	f.store.native.SeedRun(r)
	for _, selector := range []string{"view=all", "view=running", "view=held", "held=true"} {
		t.Run(selector, func(t *testing.T) {
			var past, future apicontract.RunPage
			base := "/api/runs?" + selector + "&since="
			readCurrentFailureView(t, f, base+r.CreatedAt.Format(time.RFC3339), &past)
			readCurrentFailureView(t, f, base+r.CreatedAt.Add(time.Second).Format(time.RFC3339), &future)
			if len(past.Runs) == 0 || len(future.Runs) != 0 {
				t.Fatalf("since must filter %s: %d rows at creation, %d afterward", selector, len(past.Runs), len(future.Runs))
			}
		})
	}
}

func TestRunListTodayUsesFinishTime(t *testing.T) {
	f := setup(t)
	cutoff := f.c.Now().Add(-time.Hour)
	for i, status := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunPassed} {
		r := f.seed(status)
		r.CreatedAt = cutoff.Add(-2 * time.Hour)
		r.ID = fmt.Sprintf("%032x", i+1)
		r.FinishedAt = new(cutoff)
		f.store.native.SeedRun(r)
		r.ID = fmt.Sprintf("%032x", i+3)
		r.FinishedAt = new(cutoff.Add(-time.Minute))
		f.store.native.SeedRun(r)
	}
	r := f.seed(stepmodel.RunRunning)
	r.CreatedAt = cutoff.Add(-time.Hour)
	f.store.native.SeedRun(r)
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	start := cutoff.Format(time.RFC3339)
	for i, view := range []string{"failed-today", "passed-today"} {
		var page apicontract.RunPage
		readRunJSON(t, server.Handler(), "/api/runs?view="+view+"&since="+start, &page)
		if page.Total != 1 || len(page.Runs) != 1 || page.Runs[0].ID != fmt.Sprintf("%032x", i+1) {
			t.Fatalf("%s must use finish time: %+v", view, page)
		}
	}
	checkBrowserRunTodayFacets(t, server, start)
}

func checkBrowserRunTodayFacets(t *testing.T, server *api.Server, start string) {
	t.Helper()
	for _, view := range []string{"all", "running"} {
		req := httptest.NewRequest("GET", "/api/runs?view="+view, nil)
		req.Header.Set("Authorization", "Bearer valid")
		req.Header.Set("Oberth-Web-Today-Start", start)
		reply := httptest.NewRecorder()
		server.Handler().ServeHTTP(reply, req)
		var page apicontract.RunPage
		if err := json.Unmarshal(reply.Body.Bytes(), &page); err != nil || reply.Code != 200 {
			t.Fatal(reply.Code, err, reply.Body.String())
		}
		want := 5
		if view == "running" {
			want = 1
		}
		if len(page.Runs) != want || page.Counts.Views["failed-today"] != 1 || page.Counts.Views["passed-today"] != 1 {
			t.Fatalf("browser %s history or Today counts changed: %+v", view, page)
		}
	}
}
