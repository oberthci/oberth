//go:build !ci_go

package service_test

import (
	"fmt"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"net/http/httptest"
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
	call, e := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{Repo: "widget"})
	page, e := execute(t.Context(), call, e)
	if e != nil {
		t.Fatal(e)
	}
	who := workerCaller()
	who.CredentialID = "review-reader"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	web := httptest.NewServer(server.Handler())
	defer web.Close()
	script := `const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
const [base,now,want]=process.argv.slice(1),source=name=>fs.readFileSync('../api/ui/'+name,'utf8'),reads=[];
class FixtureDate extends Date {static now(){return Date.parse(now);}}
const b=vm.createContext({URL,URLSearchParams,AbortController,Date:FixtureDate,upstreamListLimit:32,get:async path=>{
 reads.push(path);const reply=await fetch(base+path,{headers:{Authorization:'Bearer valid'}}),body=await reply.text();
 assert.equal(reply.status,200,path+' '+body);return JSON.parse(body);}});
vm.runInContext(source('issues.js').match(/^const shortIssueRepo = .*$/m)[0],b);
vm.runInContext(source('list-filter.js'),b);
vm.runInContext('const reader=listReader("runs",listCatalog(new AbortController().signal))',b);
(async()=>{for(const selector of ['widget','origin/team/widget']){
 reads.length=0;b.raw='repo:'+selector;
 const page=await vm.runInContext('reader.read(readListQuery("runs",raw),{},null)',b);
 const rows=reads.map(path=>new URL(path,base)).filter(url=>url.pathname==='/api/runs');
 assert.deepEqual(rows.map(url=>url.searchParams.getAll('repos')),[['origin/team/widget']],'canonical row request for '+selector);
 assert.deepEqual([...new Set(page.runs.map(run=>run.repo))],['origin/team/widget'],'canonical row identity for '+selector);
 assert.deepEqual(Object.keys(page.counts.repositories),['origin/team/widget'],'canonical picker identity for '+selector);
 assert.equal(page.runs.length,Number(want),'UI rows for '+selector);
 assert.equal(page.counts.views.all,Number(want),'UI All runs for '+selector);
 // The open tab shows the row total: compare the grouped counts on their own and through another tab.
 assert.equal(page.counts.repositories['origin/team/widget'],Number(want),'UI picker count for '+selector);
 b.raw='is:held repo:'+selector;
 const held=await vm.runInContext('reader.read(readListQuery("runs",raw),{},null)',b);
 assert.equal(held.counts.views.all,Number(want),'UI All runs from grouped counts for '+selector);
 console.log(selector+': UI rows='+page.runs.length+', All runs='+page.counts.views.all+', CLI='+want);
}})().catch(e=>{console.error(e);process.exitCode=1;});`
	out, e := exec.CommandContext(t.Context(), "node", "-e", script, web.URL, "2026-11-16T12:00:00Z", fmt.Sprint(len(page.Runs))).CombinedOutput()
	if e != nil {
		t.Fatalf("UI/CLI mismatch: %v\n%s", e, out)
	}
	t.Logf("%s", out)
}
