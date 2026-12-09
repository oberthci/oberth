package api_test

import (
	"encoding/json"
	"os/exec"
	"testing"
)

func TestPagesDesignDataAndTabs(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	var source string
	for _, file := range []string{"issue-views.js", "lists.js", "status.js"} {
		source += uiRequest(setup(t, nil), "/assets/"+file).Body.String() + "\n"
	}
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null),get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ')}});
 const box={h,window:{},number:String,Date,URLSearchParams,params:()=>'',console};vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 const now=Date.parse('2026-12-09T12:00:00Z'),run=(status,age=0)=>({status,created_at:new Date(now-age).toISOString()});
 assert.equal(box.repoAttention({latest_run:run('failed')},now),'last run failed');
 assert.equal(box.repoAttention({branch_count:0,latest_run:run('passed')},now),'no branches synced');
 assert.equal(box.repoAttention({latest_run:run('passed',8*86400000)},now),'no runs 7d');
 assert.equal(box.repoAttention({latest_run:run('running')},now),'');
 assert.equal(box.repoAttention({latest_run:run('passed'),ssh_identity:{display_reason:'SSH key unavailable'}},now),'SSH key unavailable');
 assert.equal(box.repoAttention({latest_run:run('passed'),branch_count:null},now),'');
 const settings=[{name:'o',value:'3',source:''},{name:'d',value:'2',source:'default'},{name:'s',value:'1',source:'chosen'}];
 const ordered=box.configurationRows(settings);assert.deepEqual(Array.from(ordered,x=>x.from),['set','default','observed']);assert.deepEqual(settings.map(x=>x.name),['o','d','s']);
 const table=box.window.OberthStatus.settings(h,{settings});assert.match(table.textContent,/Configuration in use/);assert.match(table.textContent,/Setting Value From/);
 const defs=[['activity','Activity',0],['description','Description',1],['runs','Runs',0]];
 const tabs=box.pageViewTabs(defs,'activity',key=>'/issues/42?tab='+key,'Issue detail views',false);
 assert.equal(tabs.attrs['aria-label'],'Issue detail views');assert.equal(tabs.children.length,3);assert.equal(tabs.children[0].attrs['aria-current'],'page');assert.equal(tabs.children[2].tag,'a');
 (async()=>{
 let reads=[],aborted=false;const signal={get aborted(){return aborted}};
 box.get=async(path,gotSignal)=>{assert.equal(gotSignal,signal);reads.push(path);return reads.length===1?{runs:[run('failed'),run('passed')],next_cursor:'older'}:{runs:[run('passed'),run('failed',2*86400000)],next_cursor:'must-not-read'}};
 const counts=await box.runsToday(signal,now);assert.equal(counts.total,3);assert.equal(counts.failed,1);assert.equal(reads.length,2);assert.match(reads[1],/before=older/);
 reads=[];aborted=true;await box.runsToday(signal,now);assert.equal(reads.length,0);
 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

func TestIssueDetailTabsAndRunScope(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	var source string
	for _, file := range []string{"issue-data.js", "issue-views.js", "issues.js"} {
		source += uiRequest(setup(t, nil), "/assets/"+file).Body.String() + "\n"
	}
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(x=>x!=null),append(...nodes){this.children.push(...nodes.flat(Infinity).filter(x=>x!=null))},replaceChildren(...nodes){this.children=nodes.flat(Infinity).filter(x=>x!=null)},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ')}});
 const box={h,URLSearchParams,Date,main:h('main'),location:{search:''},params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null)).toString(),fullTime:x=>x,time:x=>x,refName:x=>x,visibleIssue:()=>true,empty:words=>h('p',{},words),document:{createDocumentFragment:()=>h('fragment')}};
 vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 const find=(node,cls)=>node.attrs?.class===cls?node:node.children?.map(child=>typeof child==='object'?find(child,cls):null).find(Boolean);
 const issue=box.workspaceIssue({id:42,title:'Task',body:'The complete description',kind:'manual',state:'open',work_status:'active',repo:'origin/team/api',branch:'fix/42',occurrences:1});
 box.readWorkspaceIssue=async()=>issue;box.readIssuePage=async()=>({milestones:[]});
 let reads=[];box.get=async(path)=>{reads.push(path);return {runs:[],next_cursor:'older'}};
 (async()=>{
 for(const [query,current] of [['','Activity'],['?tab=description','Description'],['?tab=runs&run_before=previous','Runs']]) {
  box.location.search=query;box.main.children=[];const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  const tabs=find(box.main,'lens-tabs');assert.equal(tabs.children.length,3);assert.equal(tabs.children.find(node=>node.attrs['aria-current']==='page').textContent.trim(),current==='Activity'?'Activity 0':current);
  assert.match(box.main.textContent,/This issue/);assert.match(box.main.textContent,/Created/);assert.match(box.main.textContent,/Updated/);
  assert.equal(!!find(box.main,'issue-body'),current==='Description');
 }
 assert.equal(reads.length,1);const q=new URL(reads[0],'http://example.test').searchParams;assert.equal(q.get('repo'),'origin/team/api');assert.equal(q.get('ref'),'fix/42');assert.equal(q.get('before'),'previous');assert.equal(q.get('limit'),'50');
 assert.match(box.main.textContent,/Older runs/);
 const snapshot=box.main.textContent;const view={controller:{signal:{aborted:true}}};box.issueScreen(view,42);const before=box.main.textContent;await view.read();assert.equal(box.main.textContent,before);
 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
