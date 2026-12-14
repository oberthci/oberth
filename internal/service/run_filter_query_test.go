package service_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunFilterQuerySharedContract(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	other := r.Clone()
	other.ID = "dddddddddddddddddddddddddddddddd"
	other.Ref = "refs/heads/other"
	other.CommitSHA = new(strings.Repeat("d", 40))
	f.store.native.SeedRun(other)
	who := workerCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	read := func(path string) []byte {
		t.Helper()
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer valid")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		return response.Body.Bytes()
	}
	for _, q := range []string{strings.ToUpper(r.ID), strings.ToUpper(*r.CommitSHA), "TOPIC"} {
		requireFilterHTTPPage(t, read("/api/runs?query="+url.QueryEscape(q)), r.ID)
		requireFilterHTTPCounts(t, read("/api/runs/counts?query="+url.QueryEscape(q)+"&by_repo=true"))
		call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{Query: q})
		tool, err := execute(t.Context(), call, err)
		if err != nil || len(tool.Runs) != 1 || tool.Runs[0].ID != r.ID {
			t.Fatalf("shared tool contract %q: %+v %v", q, tool, err)
		}
	}
	var page apicontract.RunPage
	if err := json.Unmarshal(read("/api/runs?query=missing"), &page); err != nil || len(page.Runs) != 0 {
		t.Fatal(page, err)
	}
}

func requireFilterHTTPPage(t *testing.T, body []byte, id string) {
	t.Helper()
	var page apicontract.RunPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Runs) != 1 || page.Runs[0].ID != id || page.Total != 1 {
		t.Fatalf("query page: %+v", page)
	}
}
func requireFilterHTTPCounts(t *testing.T, body []byte) {
	t.Helper()
	var counts apicontract.RunCounts
	if err := json.Unmarshal(body, &counts); err != nil {
		t.Fatal(err)
	}
	if counts.Passed != 1 || counts.Total == nil || *counts.Total != 1 || counts.Views == nil || len(*counts.Views) != 3 {
		t.Fatalf("query counts: %+v", counts)
	}
	for _, key := range []string{"passed", "failed", "held"} {
		if _, ok := (*counts.Views)[key]; !ok {
			t.Fatalf("view count missing %q", key)
		}
	}
}

// Diagnostic timings cover the complete list/count calls, including the view counts.
func TestRunFilterCopySizeServiceMeasurement(t *testing.T) {
	p := people(t)
	seedListMeasurement(t, p)
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(t.Context(), `DELETE FROM runs WHERE sequence>5000`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.created_at',?,'$.finished_at',?,'$.commit_sha','feedface')`, at().Add(-49*time.Hour).Format(time.RFC3339Nano), at().Add(-48*time.Hour).Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	p.f.c.Runs = p.state
	p.f.c.Catalog = p.state
	p.f.restart(t)
	for _, query := range []string{"team", "feedface", "no invented match"} {
		start := time.Now() //nolint:forbidigo // Measure actual query cost without a wall-clock assertion.
		for range 5 {
			call, err := p.f.s.Views().Counts.Handler.Prepare(t.Context(), adminCaller(), apicontract.UpstreamViewArgs{Query: query, ByRepo: true})
			_, err = execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("runs=5000 query=%q complete count call with all view counts mean=%s", query, time.Since(start)/5) //nolint:forbidigo // Record measured query cost.
		start = time.Now()                                                                                        //nolint:forbidigo // Measure actual query cost without a wall-clock assertion.
		for range 5 {
			call, err := p.f.s.Service.PrepareRunList(t.Context(), adminCaller(), apicontract.RunListArgs{Query: query, Limit: 50})
			_, err = execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("runs=5000 query=%q complete list call mean=%s", query, time.Since(start)/5) //nolint:forbidigo // Record measured query cost.
	}
}
