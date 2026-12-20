//go:build !ci_go

package service_test

import (
	"fmt"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRepositoryParityRequiresNodeAndReportsLaunchError(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), self, "-test.run=^TestRunRepositoryNamesUIAndCLIParity$", "-test.v")
	command.Env = append(os.Environ(), "PATH="+t.TempDir())
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "UI/CLI mismatch: exec:") || !strings.Contains(string(output), "node") || !strings.Contains(string(output), "executable file not found") {
		t.Fatalf("missing Node did not produce the real launch failure: %v\n%s", err, output)
	}
}

func TestRunRepositoryNamesUIAndCLIParity(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunFailed)
	call, e := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{Repo: []string{"widget"}})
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
		t.Fatalf("UI/CLI mismatch: %v\n%s", e, out)
	}
}
