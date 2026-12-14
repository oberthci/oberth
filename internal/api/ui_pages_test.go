//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestPagesDesignDataAndTabs(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is unavailable")
	}
	var source string
	for _, file := range []string{"issue-views.js", "lists.js", "status.js"} {
		source += uiRequest(setup(t, nil), "/assets/"+file).Body.String() + "\n"
	}
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null),get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ')}});
 const box={h,tabGlossary:()=>null,window:{},refName:ref=>ref.replace('refs/heads/',''),number:String,Date,URLSearchParams,params:()=>'',console};vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 const now=Date.parse('2026-12-09T12:00:00Z'),run=(status,age=0)=>({status,created_at:new Date(now-age).toISOString()});
 assert.equal(box.repoAttention({latest_run:run('failed')},now),'default branch failed');
 assert.equal(box.repoAttention({branch_count:0,latest_run:run('passed')},now),'no branches synced');
 assert.equal(box.repoAttention({default_branch:'refs/heads/main',latest_run:run('passed',8*86400000),recent_runs:[run('passed')]},now),'default branch idle 7d');
 for(const [repo,reason] of [[{default_branch:'refs/heads/main',recent_runs:[{...run('failed'),ref:'refs/heads/feature'}]},'no run on main'],[{default_branch:'',recent_runs:[{...run('passed'),ref:'refs/heads/main'}]},'default branch unknown'],[{default_branch:'refs/heads/main'},'no run on main'],[{default_branch:'refs/heads/'+ 'long'.repeat(20)},'no default branch run']]) {
  assert.equal(box.repoAttention(repo,now),reason);assert.equal(box.repoMissingRun(repo),reason);assert.ok(reason.length<=40);
 }
 assert.equal(box.repoAttention({latest_run:run('running')},now),'');
 assert.equal(box.repoAttention({latest_run:run('passed'),ssh_identity:{display_reason:'SSH key unavailable'}},now),'SSH key unavailable');
 assert.equal(box.repoAttention({latest_run:run('passed'),branch_count:null},now),'');
 const settings=[{name:'o',value:'3',source:''},{name:'d',value:'2',source:'default'},{name:'s',value:'1',source:'chosen'}];
 const ordered=box.configurationRows(settings);assert.deepEqual(Array.from(ordered,x=>x.from),['set','default','observed']);assert.deepEqual(settings.map(x=>x.name),['o','d','s']);
 const table=box.window.OberthStatus.settings(h,{settings});assert.match(table.textContent,/Configuration in use/);assert.match(table.textContent,/Setting Value From/);
 const defs=[['activity','Activity',0],['description','Description',1],['runs','Runs',0]];
 const tabs=box.viewTabs(defs,'activity',key=>'/issues/42?tab='+key,'Issue detail views',false);
 assert.equal(tabs.attrs['aria-label'],'Issue detail views');assert.equal(tabs.children.length,3);assert.equal(tabs.children[0].attrs['aria-current'],'page');assert.equal(tabs.children[2].tag,'a');
 (async()=>{
 let reads=[],aborted=false;const signal={get aborted(){return aborted}};
 box.get=async(path,gotSignal)=>{assert.equal(gotSignal,signal);reads.push(path);assert.equal(path.split('?')[0],'/api/runs/counts');return {server_time:new Date(now).toISOString(),queued:2,running:3,passed:4,failed:path.includes('latest=true')?1:9,cancelled:5}};
 const counts=await box.runsToday(signal);assert.equal(counts.total,23);assert.equal(counts.failed,1);assert.deepEqual(reads,['/api/runs/counts?by_repo=true','/api/runs/counts?since=2026-12-08T12%3A00%3A00.000Z&until=2026-12-09T12%3A00%3A00.000Z','/api/runs/counts?since=2026-12-08T12%3A00%3A00.000Z&until=2026-12-09T12%3A00%3A00.000Z&latest=true']);
 reads=[];aborted=true;await box.runsToday(signal);assert.equal(reads.length,0);
 aborted=false;box.get=async path=>{reads.push(path);aborted=true;return {server_time:new Date(now).toISOString()}};await box.runsToday(signal);assert.deepEqual(reads,['/api/runs/counts?by_repo=true']);
 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

func TestIssueDetailTabsAndActivityScope(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	var source string
	for _, file := range []string{"issue-data.js", "issue-views.js", "issues.js"} {
		source += uiRequest(setup(t, nil), "/assets/"+file).Body.String() + "\n"
	}
	common := uiRequest(setup(t, nil), "/assets/app.js").Body.String()
	source += common[strings.Index(common, "function pager("):strings.Index(common, "function params(")]
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(x=>x!=null),append(...nodes){this.children.push(...nodes.flat(Infinity).filter(x=>x!=null))},replaceChildren(...nodes){this.children=nodes.flat(Infinity).filter(x=>x!=null)},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ')}});
 const box={h,number:String,statusGlossary:{},statusInfo:()=>null,tabGlossary:()=>null,URLSearchParams,Date,main:h('main'),location:{search:''},params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null)).toString(),fullTime:x=>x,time:x=>x,refName:x=>x,visibleIssue:()=>true,empty:words=>h('p',{},words),document:{createDocumentFragment:()=>h('fragment')}};
 vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 const find=(node,cls)=>node.attrs?.class===cls?node:node.children?.map(child=>typeof child==='object'?find(child,cls):null).find(Boolean);
 const issue=box.workspaceIssue({id:42,title:'Task',body:'The complete description',kind:'manual',state:'open',work_status:'',view:'working',repo:'origin/team/api',branch:'fix/42',occurrences:1,activity:Array.from({length:25},(_,i)=>({time:'2026-12-11T12:00:00Z',kind:'run',summary:'Branch run '+i,status:'passed',run_id:'run-'+i}))});
 box.readWorkspaceIssue=async()=>issue;box.readIssuePage=async()=>({milestones:[]});
 let reads=[];box.get=async(path)=>{reads.push(path);throw Error('issue detail must not read branch runs')};
 (async()=>{
 for(const [query,current] of [['','Description'],['?tab=description','Description'],['?tab=activity&milestone=7&activity_page=2','Activity']]) {
  box.location.search=query;box.main.children=[];const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  const tabs=find(box.main,'lens-tabs');assert.equal(tabs.children.length,2);assert.equal(tabs.children.find(node=>node.attrs['aria-current']==='page').textContent.trim(),current);
  assert.match(box.main.textContent,/This issue/);assert.match(box.main.textContent,/Created/);assert.match(box.main.textContent,/Updated/);
  assert.equal(!!find(box.main,'issue-body'),current==='Description');
 }
 assert.equal(reads.length,0);
 const code=find(box.main,'issue-code'),branch=code.children.find(node=>node.tag==='a'),q=new URL(branch.attrs.href,'http://example.test').searchParams;
 assert.equal(q.get('repos'),'origin/team/api');assert.equal(q.get('ref'),'fix/42');
 const history=find(box.main,'issue-history'),events=find(box.main,'issue-events');assert.equal(events.children.length,5);
 assert.deepEqual(Array.from(events.children,node=>node.attrs.href),Array.from({length:5},(_,i)=>'/runs/run-'+(20+i)));
 const pages=find(history,'pages');assert.match(pages.textContent,/21-25 of 25/);
 const newer=pages.children.find(node=>node.attrs['aria-keyshortcuts']==='ArrowLeft'),back=new URL(newer.attrs.href,'http://example.test').searchParams;
 assert.equal(back.get('tab'),'activity');assert.equal(back.get('milestone'),'7');assert.equal(back.get('activity_page'),'1');
 const view={controller:{signal:{aborted:true}}};box.issueScreen(view,42);const before=box.main.textContent;await view.read();assert.equal(box.main.textContent,before);
 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

func TestStatusOverviewPartsAndScope(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	source := ""
	for _, file := range []string{"issue-data.js", "milestones.js", "issue-views.js", "status.js"} {
		source += uiRequest(setup(t, nil), "/assets/"+file).Body.String() + "\n"
	}
	app := uiRequest(setup(t, nil), "/assets/app.js").Body.String()
	source += app[strings.Index(app, "function countText("):strings.Index(app, "function pagePosition(")]
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const h=(tag,attrs={},...children)=>({tag,attrs,get href(){return this.attrs.href},set href(value){this.attrs.href=value},children:children.flat(Infinity).filter(x=>x!=null),append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes.flat(Infinity)},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ')}});
 const calls=[],reads=[],signal={aborted:false},remedy='Ask an administrator to inspect this component.',reason='component unavailable',serverDetail='database probe: connection refused';
 const box={h,window:{},URL,location:{href:'http://test/status'},Date,time:value=>value,number:String,main:h('main'),refresh:()=>{},detail:text=>text?h('details',{},h('summary',{},'Detail'),h('pre',{},text)):null,upstreamOf:x=>x.split('/')[0],get:async(path,s)=>{assert.equal(s,signal);reads.push(path);if(path==='/api/status')return {ready:false,version:'1',settings:[],detail:serverDetail,parts:[{name:'database',ready:false,display_reason:reason,remedy}]};if(path.startsWith('/api/repos'))return {repositories:[]};if(path.startsWith('/api/issues'))return {agents:{count:3}};if(path.startsWith('/api/runs/counts'))return {server_time:'2026-12-09T12:00:00Z',queued:0,running:0,passed:0,failed:0,cancelled:0};throw Error(path)},call:async(name,args,s)=>{assert.equal(s,signal);calls.push({name,args});return {totals:{run_count:0,resumes:0,resumed_passed_runs:0,reruns_avoided:0},repositories:[]}}};
 vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 const nodes=node=>node&&typeof node==='object'?[node,...node.children.flatMap(nodes)]:[];
 (async()=>{const view={controller:{signal}};box.statusScreen(view);await view.read();
 const all=nodes(box.main),side=all.find(node=>node.tag==='aside');assert.equal(side.attrs['aria-label'],'Server parts');assert.equal(side.children.length,3,'one header, one line per component and the remedy under a part that is not ready');
 const status=nodes(side).find(node=>node.attrs.class==='failed');assert.equal(status.textContent,reason);assert.ok(!status.attrs.title,'remedy is not hover-only');
 assert.equal(nodes(side).find(node=>node.attrs.class==='part-remedy')?.textContent,remedy);
 assert.equal(all.find(node=>node.tag==='details'&&node.children[0].textContent==='Detail')?.children[1].textContent,serverDetail);assert.match(box.main.textContent,/Agents 3/);assert.match(box.main.textContent,/0 upstreams/);
 const agentLink=all.find(node=>node.tag==='a'&&node.attrs.class==='workspace-stat');assert.ok(agentLink.attrs.href.endsWith('&upstreams=*'));assert.match(agentLink.textContent,/3.*agents.*online/);
 assert.equal(all.filter(node=>['select','input','button'].includes(node.tag)).length,0);assert.equal(reads.length,6);assert.ok(reads.every(path=>!path.includes('upstream')));
 assert.equal(calls.length,1);assert.equal(calls[0].name,'run_hold_stats');assert.equal(JSON.stringify(calls[0].args),'{"since":"24h"}');
 await view.read();assert.equal(reads.length,12);assert.equal(calls.length,1,'a live refresh reuses the fix-resume statistics');
 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

// The run API is sequence-ordered. A clock reversal can put today's rows
// behind a full page of older timestamps; a timestamp is not a paging bound.
func TestRunsTodaySequenceOrderNeedsDateWindow(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/status.js").Body.String()
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const now=Date.parse('2026-12-09T12:00:00Z'),run=(status,age)=>({status,created_at:new Date(now-age).toISOString()});
 const runs=[run('passed',3600000),...Array.from({length:99},()=>run('passed',2*86400000)),run('failed',2*3600000)];
 const reads=[],signal={aborted:false};
 const box={window:{},Date:class extends Date {static now(){return Date.parse('2030-01-01T00:00:00Z')}},get:async(path,gotSignal)=>{
  assert.equal(gotSignal,signal);reads.push(path);const url=new URL(path,'http://example.test');
  if(url.pathname==='/api/runs/counts') {
   const since=url.searchParams.get('since'),until=url.searchParams.get('until');
   const selected=runs.filter(r=>(!since||Date.parse(r.created_at)>=Date.parse(since))&&(!until||Date.parse(r.created_at)<Date.parse(until)));
   return {server_time:new Date(now).toISOString(),...Object.fromEntries(['queued','running','passed','failed','cancelled'].map(status=>[status,selected.filter(r=>r.status===status).length]))};
  }
  return url.searchParams.has('before')?{runs:runs.slice(100)}:{runs:runs.slice(0,100),next_cursor:'older-sequence'};
 }};
 vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 (async()=>{const result=await box.runsToday(signal);assert.equal(result.total,2,'today rows may follow older timestamps in sequence order');assert.equal(result.failed,1);
 reads.length=0;runs.push(run('failed',-6*3600000),run('failed',0),run('cancelled',23*3600000),run('queued',24*3600000),run('running',24*3600000+1));
 const day=await box.runsToday(signal);assert.equal(day.total,4,'last 24h includes since, excludes until and future runs, independent of the client clock or local midnight');assert.equal(day.failed,1);
 assert.deepEqual(reads,['/api/runs/counts?by_repo=true','/api/runs/counts?since=2026-12-08T12%3A00%3A00.000Z&until=2026-12-09T12%3A00%3A00.000Z','/api/runs/counts?since=2026-12-08T12%3A00%3A00.000Z&until=2026-12-09T12%3A00%3A00.000Z&latest=true']);
 assert.equal(reads.length,3);})().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
