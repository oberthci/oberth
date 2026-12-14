//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"testing"
)

func TestFailedTodayRequestsCurrentCountsAndList(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/issue-views.js").Body.String() + "\n" +
		uiRequest(setup(t, nil), "/assets/run-views.js").Body.String()
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 (async()=>{for(const view of ['failed','passed','all']){
  const reads=[],signal={aborted:false};let selected;
  const box={Date,URLSearchParams,Set,location:{search:'?view='+view+'&ref=refs/heads/topic&repos=origin/team/widget'},
   listFilterBar:()=>({}),h:()=>({}),main:{append(){}},params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null)).toString(),
   upstreamParams:values=>new URLSearchParams(values).toString(),
   get:async path=>{reads.push(path);return path.startsWith('/api/repos')?{repositories:[{repo:'origin/team/widget'}]}:{server_time:'2026-12-09T12:00:00Z',failed:59,passed:4,repositories:[],views:{passed:[],failed:[],held:[]}}},
   upstreamRuns:async query=>{selected=query;signal.aborted=true;return {runs:[]}}};
  vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
  const screen={controller:{signal}};await box.runsScreen(screen);await screen.read();
  assert.equal(selected.latest,view==='failed'?true:null);assert.equal(selected.status,view==='all'?null:view);
  assert.equal(selected.ref,'refs/heads/topic');assert.deepEqual(Array.from(selected.repos),['origin/team/widget']);
  const current=reads.filter(path=>path.startsWith('/api/runs/counts?'));
  assert.equal(current.length,1);const q=new URL(current[0],'http://local').searchParams;
  assert.equal(selected.since,view==='all'?null:'2026-12-08T12:00:00.000Z');assert.equal(q.get('ref'),'refs/heads/topic');assert.equal(q.get('by_repo'),'true');
 }})().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
