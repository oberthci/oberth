package service_test

import (
	"fmt"
	"net/url"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunListSearchUsesCallerVisibleText(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := people(t)
			if real {
				p.f.c.Runs, p.f.c.Catalog = p.state, p.state
				p.f.restart(t)
			}
			seedSearchDisclosureRuns(t, p, real)
			worker, administrator := workerCaller(), adminCaller()
			administrator.Actor.Scope = worker.Actor.Scope
			for _, who := range []apicontract.Caller{worker, administrator, worker} {
				who.CredentialID = "test-credential"
				server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
				for _, test := range []struct {
					words   string
					visible bool
				}{
					{"fixturecapture", who.Actor.Admin},
					{"fixturelock", who.Actor.Admin},
					{"fixturebarelock", false},
					{"waiting for a node", false}, // A passed run no longer shows its wait.
					{"exceeding available memory", true},
				} {
					assertVisibleRunSearch(t, test.words, test.visible, func(path string, page *apicontract.RunPage) {
						readListWire(t, server, path, page)
					})
				}
			}
		})
	}
}

func seedSearchDisclosureRuns(t *testing.T, p *peopleFixture, real bool) {
	t.Helper()
	cases := []struct {
		status     stepmodel.RunStatus
		reason     string
		diagnostic *stepmodel.NativeDiagnostic
	}{
		{stepmodel.RunFailed, "step failed", &stepmodel.NativeDiagnostic{Source: "workflow", Cause: "oom", Evidence: "fixturecapture"}},
		{stepmodel.RunFailed, "waiting for mutex fixturelock", &stepmodel.NativeDiagnostic{Source: "workflow", Cause: "lock", Evidence: "fixturelock"}},
		{stepmodel.RunFailed, "waiting for mutex fixturebarelock", nil},
		{stepmodel.RunPassed, "waiting for a node", nil},
	}
	for i, example := range cases {
		id := fmt.Sprintf("abcdef%026x", i+8)
		if real {
			seedRepositoryScopeRun(t, p, repository, id)
		} else {
			run := p.f.seed(stepmodel.RunRunning)
			run.ID = id
			p.f.store.native.SeedRun(run)
		}
		current, err := p.f.c.Runs.Run(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.f.c.Runs.Finish(t.Context(), stateport.Action{Actor: "worker"}, stateport.RunUpdate{ID: id, Revision: current.Revision,
			Status: example.status, Reason: example.reason, Detail: "fixture opaque diagnostic", Diagnostic: example.diagnostic}); err != nil {
			t.Fatal(err)
		}
	}
}

func assertVisibleRunSearch(t *testing.T, words string, visible bool, read func(string, *apicontract.RunPage)) {
	t.Helper()
	var page apicontract.RunPage
	read("/api/runs?upstreams=origin&query="+url.QueryEscape(words), &page)
	want := 0
	if visible {
		want = 1
	}
	if page.Total != want || len(page.Runs) != want || page.Counts.Views["all"] != want || page.Counts.Repositories[repository] != want {
		t.Fatalf("query %q expected %d visible matches: rows=%d, total=%d, counts=%+v", words, want, len(page.Runs), page.Total, page.Counts)
	}
}
