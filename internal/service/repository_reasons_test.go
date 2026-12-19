package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Both list transports and the scoped read behind a row tap carry the same
// whole-word reason. Branch names never become an unbounded message.
func TestRepositoryReasonsWholeRESTAndMCP(t *testing.T) {
	for _, tc := range []struct {
		name, branch, want         string
		status                     stepmodel.RunStatus
		age, other                 time.Duration
		empty, unknown, unreadable bool
	}{
		{name: "no run", branch: "main", want: "no default branch run"},
		{name: "long branch", branch: strings.Repeat("long-branch-", 20), want: "no default branch run"},
		{name: "unicode branch", branch: strings.Repeat("界", 40), want: "no default branch run"},
		{name: "unknown default", unknown: true, want: "default branch unknown"},
		{name: "empty mirror", branch: "main", empty: true, want: "no branches synced"},
		{name: "failed", branch: "main", status: stepmodel.RunFailed, want: "default branch failed"},
		{name: "idle", branch: "main", status: stepmodel.RunPassed, age: 7 * 24 * time.Hour, want: "default branch idle 7d"},
		{name: "recent", branch: "main", status: stepmodel.RunPassed, age: 7*24*time.Hour - time.Second},
		{name: "idle but other branch ran", branch: "main", status: stepmodel.RunPassed, age: 7 * 24 * time.Hour, other: time.Hour},
		{name: "idle and other branch idle", branch: "main", status: stepmodel.RunPassed, age: 8 * 24 * time.Hour, other: 7 * 24 * time.Hour, want: "default branch idle 7d"},
		{name: "running", branch: "main", status: stepmodel.RunRunning},
		{name: "unreadable mirror", branch: "main", status: stepmodel.RunPassed, unreadable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			ref := "refs/heads/" + tc.branch
			f.source.Default = func(context.Context, string) (string, error) {
				if tc.unknown {
					return "", fixtureProblem()
				}
				return ref, nil
			}
			if !tc.empty {
				f.git.Refs = []gitport.Ref{{Name: ref}}
			}
			if tc.unreadable {
				f.git.RefError = fixtureProblem()
			}
			if tc.status != "" {
				f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: runID, Repo: repository, Ref: ref, Status: tc.status, CreatedAt: at().Add(-tc.age)}})
			}
			if tc.other != 0 {
				f.store.native.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: strings.Repeat("b", 32), Repo: repository, Ref: "refs/heads/fix/other", Status: stepmodel.RunFailed, CreatedAt: at().Add(-tc.other)}})
			}
			checkWholeRepositoryReasonTransports(t, f, tc.want)
		})
	}
}

func checkWholeRepositoryReason(t *testing.T, body []byte, want string) {
	t.Helper()
	var page struct {
		Repositories []map[string]json.RawMessage `json:"repositories"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Repositories) != 1 {
		t.Fatal(string(body), err)
	}
	var reason string
	if raw := page.Repositories[0]["display_reason"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &reason); err != nil {
			t.Fatal(err)
		}
	}
	if reason != want || publicerr.CheckMessage(reason, 40) != nil {
		t.Fatalf("repository reason %q, want %q (whole, <=40 characters)", reason, want)
	}
}

func TestRepositoryReasonIdentityPrecedesOtherFaults(t *testing.T) {
	p := people(t)
	p.f.c.People.Administration.(*testAdministration).RepositoryKey = func(context.Context, stateport.Repository, string) (apicontract.RepositoryIdentity, error) {
		return apicontract.RepositoryIdentity{}, fixtureProblem()
	}
	p.f.restart(t)
	page := listRepos(t, p.f, workerCaller(), true)
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	checkWholeRepositoryReason(t, raw, "SSH identity refused.")
}

func checkWholeRepositoryReasonTransports(t *testing.T, f *fixture, want string) {
	t.Helper()
	who := workerCaller()
	who.CredentialID = "credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	for _, path := range []string{"/api/repos?recent_runs=true", "/api/repos?repo=" + repository} {
		rest := scopedHTTPRequest(server, "GET", path, "")
		if rest.Code != 200 {
			t.Fatal(rest.Code, rest.Body.String())
		}
		checkWholeRepositoryReason(t, rest.Body.Bytes(), want)
	}
	mcp := scopedMCPRequest(server, "repo_list", `{}`)
	if mcp.Code != 200 {
		t.Fatal(mcp.Code, mcp.Body.String())
	}
	checkWholeRepositoryReason(t, []byte(scopeMCPBody(t, mcp)), want)
}
