package main

import (
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestRunListSinceAgreesAcrossCLIAndMCP(t *testing.T) {
	f := newHeldStatusFixture(t)
	server := liveLogAPI(t, f.svc.Bindings())
	for _, tc := range []struct {
		name string
		at   time.Time
		want int
	}{
		{"at creation", f.run.CreatedAt, 2},
		{"after creation", f.run.CreatedAt.Add(time.Nanosecond), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			since := tc.at.Format(time.RFC3339Nano)
			repo := f.run.Repo
			cli, diag, code := runAgreementCLI(t, f, []string{"run", "list", "--repo", repo, "--since", since, "--json"})
			if code != 0 {
				t.Fatal(code, diag)
			}
			mcp := heldStatusTool(t, server, "run_list", apicontract.RunListArgs{Repo: []string{repo}, Since: since})
			query := url.Values{"repo": {repo}, "since": {since}}.Encode()
			rest := siblingWebRead(t, server, "/api/runs?"+query, "")
			assertRunListSinceJSON(t, tc.want, mcp, []byte(cli), rest)
		})
	}
}

func assertRunListSinceJSON(t *testing.T, want int, mcp []byte, responses ...[]byte) {
	t.Helper()
	var page apicontract.RunPage
	if err := json.Unmarshal(mcp, &page); err != nil || len(page.Runs) != want || page.Total != want {
		t.Fatalf("MCP wanted %d runs: %s (%v)", want, mcp, err)
	}
	var expected any
	if err := json.Unmarshal(mcp, &expected); err != nil {
		t.Fatal(err)
	}
	for _, response := range responses {
		var got any
		if err := json.Unmarshal(response, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("run list JSON differs:\nResponse: %s\nMCP: %s", response, mcp)
		}
	}
}

func TestRunListTodayCountsAgreeAcrossCLIAndMCPAndREST(t *testing.T) {
	f := newHeldStatusFixture(t)
	server := liveLogAPI(t, f.svc.Bindings())
	for _, view := range []string{"all", "running", "held", "failed-today", "passed-today"} {
		t.Run(view, func(t *testing.T) {
			args := apicontract.RunListArgs{View: view, Repo: []string{f.run.Repo}, Since: f.run.CreatedAt.Format(time.RFC3339Nano)}
			words := []string{"run", "list", "--view", view, "--repo", f.run.Repo, "--since", args.Since, "--json"}
			cli, diag, code := runAgreementCLI(t, f, words)
			if code != 0 {
				t.Fatal(code, diag)
			}
			mcp := heldStatusTool(t, server, "run_list", args)
			query := url.Values{"view": {view}, "repo": {f.run.Repo}, "since": {args.Since}}.Encode()
			rest := siblingWebRead(t, server, "/api/runs?"+query, "")
			var page apicontract.RunPage
			if err := json.Unmarshal(mcp, &page); err != nil {
				t.Fatal(err)
			}
			assertRunListSinceJSON(t, page.Total, mcp, []byte(cli), rest)
			today := view == "failed-today" || view == "passed-today"
			for _, key := range []string{"failed-today", "passed-today"} {
				count, present := page.Counts.Views[key]
				if present != today || count != 0 {
					t.Errorf("%s: %s presence=%t count=%d, want presence=%t count=0", view, key, present, count, today)
				}
			}
		})
	}
}
