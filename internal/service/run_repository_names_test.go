package service_test

import (
	"encoding/json"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"net/url"
	"strings"
	"testing"
)

func TestRunRepositorySetExactScopedReader(t *testing.T) {
	p, who := repositoryScopeFixture(t)
	seedRepositoryScopeRun(t, p, repository, runID)
	seedRepositoryScopeRun(t, p, neighboringRepository, "abcdef02000000000000000000000002")
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	for _, path := range []string{"/api/runs?", "/api/runs/counts?by_repo=true&"} {
		one := scopedHTTPRequest(server, "GET", path+"repo="+url.QueryEscape(repository), "")
		param := "repo="
		if strings.Contains(path, "/counts") {
			param = "repos="
		}
		set := scopedHTTPRequest(server, "GET", path+param+url.QueryEscape(repository), "")
		if one.Code != 200 || set.Code != 200 || strings.Contains(set.Body.String(), neighboringRepository) {
			t.Fatal(one.Code, set.Code, set.Body.String())
		}
		// Ignore independent server timestamp observations while comparing values.
		var a, b map[string]any
		_ = json.Unmarshal(one.Body.Bytes(), &a)
		_ = json.Unmarshal(set.Body.Bytes(), &b)
		delete(a, "server_time")
		delete(b, "server_time")
		aj, _ := json.Marshal(a)
		bj, _ := json.Marshal(b)
		if string(aj) != string(bj) {
			t.Fatal("single/set changed scope", string(aj), string(bj))
		}
		hidden := scopedHTTPRequest(server, "GET", path+param+url.QueryEscape(repository)+"&"+param+url.QueryEscape(neighboringRepository), "")
		if hidden.Code != 404 || strings.Contains(hidden.Body.String(), neighboringRepository) {
			t.Fatal("same-upstream repository scope not preserved", hidden.Code, hidden.Body.String())
		}
	}
}
