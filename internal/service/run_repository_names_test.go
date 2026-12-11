package service_test

import (
	"encoding/json"
	"fmt"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"net/url"
	"os/exec"
	"strings"
	"testing"
)

func TestRunRepositoryNamesUIAndCLIParity(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunFailed)
	call, e := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{Repo: "widget"})
	page, e := execute(t.Context(), call, e)
	if e != nil {
		t.Fatal(e)
	}
	who := workerCaller()
	who.CredentialID = "review-reader"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	resolved := scopedHTTPRequest(server, "GET", "/api/repos?repo=widget&names_only=true&archived=include", "")
	if resolved.Code != 200 {
		t.Fatal(resolved.Code, resolved.Body.String())
	}
	all := scopedHTTPRequest(server, "GET", "/api/runs/counts?by_repo=true", "")
	if all.Code != 200 {
		t.Fatal(all.Code, all.Body.String())
	}
	t.Logf("CLI bare repo returned %d runs; HTTP grouped counts=%s", len(page.Runs), all.Body.String())
	script := `const fs=require('node:fs'),vm=require('node:vm');const b={URLSearchParams,params:v=>new URLSearchParams(v).toString(),get:async()=>JSON.parse(process.argv[3])};vm.createContext(b);vm.runInContext(fs.readFileSync('../api/ui/run-views.js','utf8'),b);(async()=>{for(const selector of ['repos=widget','repos=origin/team/widget']){b.selected=await vm.runInContext('resolveRunRepos(new URLSearchParams("'+selector+'"))',b);if(String(b.selected)!=='origin/team/widget')throw Error('wrong canonical picker identity '+b.selected);b.counts=JSON.parse(process.argv[1]);const n=vm.runInContext('runViewCount(selectedRunCounts(counts,selected),"all")',b);if(n!==Number(process.argv[2]))throw Error('UI All runs='+n+', CLI='+process.argv[2]);}})().catch(e=>{console.error(e);process.exitCode=1;});`
	out, e := exec.CommandContext(t.Context(), "node", "-e", script, all.Body.String(), fmt.Sprint(len(page.Runs)), resolved.Body.String()).CombinedOutput()
	if e != nil {
		t.Fatalf("UI/CLI mismatch: %s", out)
	}
}
func TestRunRepositorySetExactScopedReader(t *testing.T) {
	p, who := repositoryScopeFixture(t)
	seedRepositoryScopeRun(t, p, repository, runID)
	seedRepositoryScopeRun(t, p, neighboringRepository, "abcdef02000000000000000000000002")
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	for _, path := range []string{"/api/runs?", "/api/runs/counts?by_repo=true&"} {
		one := scopedHTTPRequest(server, "GET", path+"repo="+url.QueryEscape(repository), "")
		set := scopedHTTPRequest(server, "GET", path+"repos="+url.QueryEscape(repository), "")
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
		hidden := scopedHTTPRequest(server, "GET", path+"repos="+url.QueryEscape(repository)+"&repos="+url.QueryEscape(neighboringRepository), "")
		if hidden.Code != 404 || strings.Contains(hidden.Body.String(), neighboringRepository) {
			t.Fatal("same-upstream repository scope not preserved", hidden.Code, hidden.Body.String())
		}
	}
}
