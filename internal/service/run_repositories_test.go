package service_test

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunRepositorySetUsesSingleRepositoryScope(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	second, hidden := "origin/team/second", "private/team/hidden"
	for i, repo := range []string{second, hidden, "origin/team/third"} {
		f.store.native.SeedRepository(stateport.Repository{ID: int64(i + 2), Upstream: strings.Split(repo, "/")[0], Name: strings.TrimPrefix(repo, strings.Split(repo, "/")[0]+"/"), Canonical: repo})
		r.ID = strings.Repeat(string(rune('b'+i)), 32)
		r.Repo = repo
		f.store.native.SeedRun(r)
	}
	who := workerCaller()
	who.CredentialID = "set-reader"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	read := func(path string) (int, string) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer valid")
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	selected := "repo=" + url.QueryEscape(repository) + "&repo=" + url.QueryEscape(second)
	code, body := read("/api/runs?" + selected)
	var page apicontract.RunPage
	if json.Unmarshal([]byte(body), &page) != nil || code != 200 || len(page.Runs) != 2 {
		t.Fatal("selected union", code, body)
	}
	assertRepositoryFacetKeepsOthers(t, read, second, hidden)
	code, body = read("/api/runs/counts?by_repo=true&" + strings.ReplaceAll(selected, "repo=", "repos="))
	var counts apicontract.RunCounts
	if json.Unmarshal([]byte(body), &counts) != nil || code != 200 || counts.Failed != 2 {
		t.Fatal("selected counts", code, body)
	}
	assertRepositorySetCLIParity(t, f, counts)

	assertRepositorySetScope(t, read, selected)
}

// One selected repository narrows the rows, not the choice of the others.
func assertRepositoryFacetKeepsOthers(t *testing.T, read func(string) (int, string), other, hidden string) {
	t.Helper()
	code, body := read("/api/runs?repo=" + url.QueryEscape(repository))
	var page apicontract.RunPage
	if json.Unmarshal([]byte(body), &page) != nil || code != 200 || page.Total != 1 ||
		page.Counts.Repositories[other] != 1 || len(page.Suggestions.Repos) != 3 || strings.Contains(body, hidden) {
		t.Fatal("repository facet", code, body)
	}
}

func assertRepositorySetCLIParity(t *testing.T, f *fixture, counts apicontract.RunCounts) {
	t.Helper()
	// The CLI and HTTP share handlers: sum each single-repository CLI read.
	sum := 0
	for _, repo := range []string{repository, "origin/team/second"} {
		call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{Repo: []string{repo}})
		got, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		sum += len(got.Runs)
	}
	if counts.Failed != sum {
		t.Fatal("CLI parity", counts, sum)
	}
}

func assertRepositorySetScope(t *testing.T, read func(string) (int, string), selected string) {
	t.Helper()
	for _, path := range []string{"/api/runs?", "/api/runs/counts?by_repo=true&"} {
		param := "repo="
		selection := selected
		if strings.Contains(path, "/counts") {
			param = "repos="
			selection = strings.ReplaceAll(selected, "repo=", param)
		}
		code, body := read(path + param + url.QueryEscape("origin/team/second"))
		if code != 200 || strings.Contains(body, "private/team/hidden") {
			t.Fatal(code, body)
		}
		code, body = read(path + selection + "&" + param + url.QueryEscape("private/team/hidden"))
		if code != 404 || strings.Contains(body, "private/team/hidden") {
			t.Fatal("set escaped single-repo scope", code, body)
		}
	}
}
