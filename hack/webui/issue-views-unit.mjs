import {fixtureIssueView} from './workspace-fixture.mjs';
import {uiSource} from '../test-support/ui-source.mjs';
import {readFile,readdir} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={URLSearchParams,milestoneAgents:()=>null};vm.createContext(box);
vm.runInContext(await uiSource('issue-data.js'),box);
vm.runInContext(await uiSource('issue-views.js'),box);
const common=await readFile(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
vm.runInContext(common.slice(common.indexOf('function pager('),common.indexOf('function params(')),box);
const plain=v=>JSON.parse(JSON.stringify(v));
test('viewTabs is the sole owner of tab strip rendering across UI assets',async()=>{
 const root=new URL('../../internal/api/ui/',import.meta.url),owners=[];
 for(const name of await readdir(root))if(name.endsWith('.js')){
  const source=await readFile(new URL(name,root),'utf8');
  owners.push(...Array.from(source.matchAll(/["']lens-tabs\b/g),()=>name));
 }
 assert.deepEqual(owners,['issue-views.js'],'a second tab renderer duplicates navigation, disabled and ARIA decisions');
 assert.match(box.viewTabs.toString(),/["']lens-tabs\b/);
});
test('shared tabs preserve zero, unknown, omitted counts, tones and reachable empty detail',()=>{
 const tabsBox={h:(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)}),number:String,tabGlossary:()=>null};
 vm.createContext(tabsBox);vm.runInContext(box.viewTabs.toString(),tabsBox);
 const defs=[['empty','Empty',0,'idle'],['known','Known',12,'merged'],['unknown','Unknown',null],['description','Description']];
 for(const disableEmpty of [true,false]){
  const calls=[],tabs=tabsBox.viewTabs(defs,'empty',key=>{calls.push(key);return '/tabs?view='+key;},'Views',disableEmpty);
  assert.equal(tabs.attrs.role,'navigation');assert.equal(tabs.attrs['aria-label'],'Views');
  for(const [index,tab] of tabs.children.filter(n=>n.attrs.class?.startsWith('ltab')).entries()){
   const [key,,count,tone]=defs[index],disabled=disableEmpty&&count===0;
   assert.equal(tab.tag,disabled?'span':'a');assert.equal(tab.attrs.href,disabled?null:'/tabs?view='+key);
   assert.equal(tab.attrs['aria-disabled'],disabled?'true':null);assert.equal(tab.attrs['aria-current'],key==='empty'?'page':null);
   assert.equal(tab.attrs.class,'ltab '+key+(tone?' '+tone:'')+(disabled?' none':''));
   assert.equal(tab.children.length,count===undefined?1:2);
   if(count!==undefined)assert.equal(tab.children[1].children[0],count===null?'?':String(count));
  }
  assert.deepEqual([...new Set(calls)],disableEmpty?['known','unknown','description','empty']:defs.map(([key])=>key));
 }
});
function reader(rows) {
 return async q=>{
  const selected=rows.filter(i=>(q.state==='all'||(q.state||'open')===i.state)&&(!q.view||q.view==='all'||q.view===i.view));
  let page=selected.filter(i=>(!q.before||i.id<q.before)&&(!q.after||i.id>q.after));
  page=q.after?page.slice(-50):page.slice(0,50);
  const offset=page.length?selected.filter(i=>i.id>page[0].id).length:0;
  return {issues:page,total:selected.length,offset,next_before:page.length&&offset+page.length<selected.length?page.at(-1).id:0,next_after:page.length&&offset?page[0].id:0,counts:{}};
 };
}
test('each view delegates one stream and preserves paging in both directions',async()=>{
 for(const [key,selector] of [['working','working'],['review','review'],['blocked','blocked'],['idle','idle'],['merged','merged']]){
  const rows=Array.from({length:137},(_,k)=>({id:900-k,state:'open',view:selector}));
  box.readIssuePage=reader(rows);const pages=[];let before;
  do{const p=await box.readIssueView({before},key);pages.push(p);before=p.next_before;}while(before);
  assert.deepEqual(pages.flatMap(p=>plain(p.issues)),rows);assert.deepEqual(pages.map(p=>p.offset),[0,50,100]);
  for(let k=pages.length-1;k>0;k--){const p=await box.readIssueView({after:pages[k].next_after},key);assert.deepEqual(plain(p.issues),plain(pages[k-1].issues));}
 }
});
test('All always counts and reads open issues, including in a milestone',async()=>{
 assert.equal(box.issueViewCount({views:{working:4}},'working'),4);
 assert.equal(box.issueViewCount({merged:null,views:{merged:2}},'merged'),2);
 for(const choice of [{},{milestone:'7'}]){
  assert.equal(box.issueViewState('all',choice),'open');
  assert.equal(box.issueViewCount({open:24,closed:3},'all',choice),24);
  assert.equal(box.issueViewCount({open:24,closed:3},'closed',choice),3);
  const calls=[];box.readIssuePage=async q=>{calls.push(q);return {};};await box.readIssueView(choice,'all');
  assert.equal(calls.length,1);assert.equal(calls[0].state,'open');
 }
});
test('zero view counts are disabled text and positive tabs keep explicit view links',()=>{
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(),append(...nodes){this.children.push(...nodes);}});
 box.tabGlossary=()=>box.h('button',{class:'status-info'});
 box.number=value=>String(value||0);
 box.params=values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString();
 const controls=box.issueViewTabs({counts:{open:2,blocked:1,views:{blocked:1,backlog:1}}},{view:'working'},0),tabs=controls.children.filter(n=>n.attrs?.class?.startsWith('ltab'));
 assert.equal(controls.children.filter(n=>n?.attrs?.class==='status-info').length,1);
 assert.ok(tabs.every(n=>!n.children.some(c=>c?.tag==='button')),'tabs have no individual glossary controls');
 assert.equal(tabs.length,8);
 for(const tab of tabs){
  const zero=tab.children[1].children[0]==='0';
  assert.equal(tab.tag,zero?'span':'a');
  if(zero){assert.equal(tab.attrs['aria-disabled'],'true');assert.equal(tab.attrs.href,null);}
  else assert.ok(new URL(tab.attrs.href,'http://test').searchParams.has('view'));
 }
 assert.equal(tabs[0].children[0].children[0],'Open');assert.equal(tabs[1].children[0].attrs['data-short'],'Work');assert.equal(tabs[1].children[0].children[0],'Working');assert.equal(tabs[1].attrs['aria-current'],'page');
});

test('working reads one working stream without status or stale probes',async()=>{
 const calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[],total:0,offset:0,counts:{}};};
 await box.readIssueView({},'working');await box.readIssueView({before:4},'working');
 assert.equal(calls.length,2);assert.ok(calls.every(q=>q.view==='working'&&!q.work_status&&!q.stale&&!q.workspace));
});
test('issue choices ignore deleted status URL keys',async()=>{
 const source=await readFile(new URL('../../internal/api/ui/issues.js',import.meta.url),'utf8');
 const choices={URLSearchParams};vm.createContext(choices);
 vm.runInContext(source.slice(0,source.indexOf('const number'))+';globalThis.choice = issueChoice;',choices);
 const choice=choices.choice(new URLSearchParams('state=closed&work_status=waiting&stale=true&unassigned=true&view=review'));
 assert.equal(choice.view,'review');
 for(const key of ['state','work_status','stale','unassigned'])assert.ok(!Object.hasOwn(choice,key),'deleted key '+key+' is still read');
 assert.equal(typeof box.issueFilterView,'undefined','filter translation shim still exists');
});
test('workspace adapter lets count-only reads avoid the workspace payload',async()=>{
 const calls=[],adapter={upstreamIssues:async choice=>{calls.push(choice);return {issues:[],counts:{open:3}};}};vm.createContext(adapter);
 vm.runInContext(await uiSource('issue-data.js'),adapter);
 await adapter.readIssuePage({limit:1});await adapter.readIssuePage({limit:1},undefined,true);
 assert.equal(Object.hasOwn(calls[0],"returnView"),false);
 assert.equal(calls[0].workspace,false);assert.equal(calls[1].workspace,true);
});
test('working rows start without waiting for workspace metadata',async()=>{
 let finish;const calls=[];
 box.readIssuePage=q=>{calls.push(q);return new Promise(resolve=>{finish=()=>resolve({issues:[],total:4,offset:0,counts:{}});});};
 const pending=box.readIssueView({},'working');
 assert.equal(calls.length,1);assert.equal(calls[0].view,'working');assert.equal(Object.hasOwn(calls[0],"work_status"),false);
 finish();assert.equal((await pending).total,4);
});

test('milestone navigation clears status and cursors while retaining visible scope',()=>{
 const choice={view:'working',before:9,after:10,kind:'manual',milestone:8,query:'term',repo:'origin/team/api',label:'ready'};
 const q=new URL(box.milestoneURL(choice,7),'http://test').searchParams;
 assert.equal(q.get('view'),'all');assert.equal(q.get('milestone'),'7');assert.equal(q.has('returnView'),false);
 for(const key of ['before','after','kind'])assert.equal(q.has(key),false,key);
 for(const key of ['repo','label','query'])assert.equal(q.get(key),choice[key]);
 const clear=new URL(box.milestoneURL(choice,''),'http://test').searchParams;
 assert.equal(clear.get('view'),'working');assert.equal(clear.has('milestone'),false);
});

test('workspace counts use plain digits and the glossary uses the owner names',async()=>{
 const ui=await readFile(new URL('../../internal/api/ui/issues.js',import.meta.url),'utf8');
 const formatting={};vm.createContext(formatting);vm.runInContext(ui.slice(ui.indexOf('const number ='),ui.indexOf('\nfunction span'))+'\nglobalThis.countNumber=number;',formatting);
 assert.equal(formatting.countNumber(2046),'2046');
 assert.equal(formatting.countNumber(1.23456789),'1.235','shared statistics keep their existing rounding');
 const glossary={};vm.createContext(glossary);vm.runInContext(await readFile(new URL('../../internal/api/ui/status-glossary.js',import.meta.url),'utf8')+'\nglobalThis.glossary=statusGlossary;',glossary);
 assert.equal(glossary.glossary.merged,'On main or released. Close it when done.');
 for(const name of ['working','review','blocked','idle','merged'])assert.ok(glossary.glossary[name]);
 assert.equal(glossary.glossary['can close'],undefined);assert.equal(glossary.glossary.shipping,undefined);
});

test('Blocked title preserves the complete reason and legacy fallback',()=>{
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)});box.issueLabels=()=>[];
 for(const reason of [undefined,'W'.repeat(40)]){
  const cell=box.issueTitleCell({title:'Work',work_status:'waiting',waiting_reason:reason});
  assert.equal(cell.children.at(-1).children[0],reason||'no reason given');
 }
});

test('row pills use the server view even when authored active has no claim',async()=>{
 const adapter={};vm.createContext(adapter);vm.runInContext(await uiSource('issue-data.js'),adapter);
 assert.equal(adapter.workspaceIssue({work_status:'',view:'backlog'}).status,'backlog');
 assert.equal(adapter.workspaceIssue({work_status:'review',view:'working'}).status,'working');
});

test('released title reason names the observed version without changing wire fields',async()=>{
 box.h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)});
 box.issueLabels=()=>[];const refs={};vm.createContext(refs);vm.runInContext(await uiSource('issue-data.js'),refs);
 box.releaseVersion=refs.releaseVersion;box.refName=ref=>'tag '+refs.releaseVersion(ref);
 const issue={title:'Shipped',work_status:'waiting',waiting_reason:'W'.repeat(40),delivery:'released',released_in:'refs/tags/v0.30.46'};
 const cell=box.issueTitleCell(issue);
 assert.equal(cell.children.at(-1).children[0],'released v0.30.46');
 assert.ok(!cell.children.some(n=>n.attrs?.class==='blocked-reason'),'release evidence wins over stale authored waiting status');
 assert.equal(issue.released_in,'refs/tags/v0.30.46');
 for(const delivery of ['merged','none',undefined])assert.ok(!box.issueTitleCell({...issue,delivery}).children.some(n=>n.attrs?.class==='issue-reason'));
});

test('Open and six disjoint open views include Backlog before Closed',async()=>{
 const defs=vm.runInContext('issueViews',box);
 assert.deepEqual(plain(defs),[['all','Open'],['working','Working'],['review','Review'],['blocked','Blocked'],['idle','Idle'],['merged','Merged'],['backlog','Backlog'],['closed','Closed']]);
 const counts={open:64,closed:3,views:{working:5,review:4,blocked:3,idle:2,merged:10,backlog:40}};
 assert.equal(defs.filter(([k])=>!['all','closed'].includes(k)).reduce((n,[k])=>n+box.issueViewCount(counts,k),0),box.issueViewCount(counts,'all'));
 const calls=[];box.readIssuePage=async q=>{calls.push(q);return {};};await box.readIssueView({},'backlog');assert.equal(calls[0].view,'backlog');

});

test('every issue view shares columns with Status only on Open',()=>{
 const common=[['#','issue-id'],['Issue','issue-title'],['Repo','place'],['Agent','agent'],['Last activity','touched']];
 for(const [view] of vm.runInContext('issueViews',box)){
  const expected=view==='all'?[...common.slice(0,3),['Status','state-heading'],...common.slice(3)]:common;
  assert.deepEqual(plain(box.issueViewColumns(view)),expected,view);
 }
});

 test('release text has one producer for the title and detail code',async()=>{
  const issue={delivery:'released',released_in:'refs/tags/v0.30.46'};
  assert.equal(box.releasedText(issue),'released v0.30.46');
  assert.equal(box.workspaceIssue(issue).code.delivery,box.releasedText(issue));
  for(const delivery of ['merged','none',undefined])assert.equal(box.releasedText({...issue,delivery}),null);
  assert.equal(box.releasedText({delivery:'released'}),null);
  assert.equal(box.workspaceIssue({delivery:'released'}).code.delivery,'released');
  const views=await readFile(new URL('../../internal/api/ui/issue-views.js',import.meta.url),'utf8');
  assert.doesNotMatch(views,/['"]released ['"]|releaseVersion\(/,'title must reuse the detail release text producer');
 });

test('workspace fixtures keep delivery and handoffs ahead of live work and ended claims idle',()=>{
 const live={expires_at:'2026-11-16T20:25:00Z'},ended={...live,ended_at:'2026-11-16T20:21:59Z'};
 for(const [issue,want] of [
  [{state:'closed',delivery:'merged',lock:live},'closed'],
  [{work_status:'review',lock:live},'review'],
  [{work_status:'waiting',lock:live},'blocked'],
  [{delivery:'merged',work_status:'review',lock:live},'merged'],
  [{delivery:'released',lock:live},'merged'],
  [{lock:live},'working'],[{run_live:true},'working'],
  [{lock:ended},'idle'],[{last_worker:ended},'idle'],
  [{lock:{expires_at:'2026-11-16T20:21:59Z',migrated:true}},'idle'],
  [{},'backlog'],
 ])assert.equal(fixtureIssueView(issue),want,JSON.stringify(issue));
});


test('Agents is the third shared tab with vendor title, link and zero tone',async()=>{
 const ui={h:(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)}),number:String,URLSearchParams,tabGlossary:()=>null,
  params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null)).toString(),vendorName:{chatgpt:'ChatGPT',claude:'Claude'}};
 vm.createContext(ui);vm.runInContext(await uiSource('milestones.js'),ui);vm.runInContext(await uiSource('issue-views.js'),ui);
 for(const online of [0,1,10,12345]) {
  const strip=ui.issueViewTabs({presence:{online,vendors:{chatgpt:online}},counts:{open:18,views:{working:11}}},{view:'agents'});
  const tabs=strip.children.filter(n=>n.attrs.class?.startsWith('ltab')),agent=tabs[2];
  assert.equal(agent.attrs.class,'ltab agents'+(online===0?' none':''));assert.equal(agent.tag,'a');
  assert.equal(agent.attrs.href,'/issues?agents=online');assert.equal(agent.attrs.title,'ChatGPT '+online);assert.equal(agent.attrs['aria-current'],'page');
  assert.equal(agent.children[0].children[0],'Agents');assert.equal(agent.children[1].tag,'b');assert.equal(agent.children[1].children[0],String(online));
 }
});
test('both shared workspaces keep tabs within the list before a sibling side box',()=>{
 const ui={h:(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null)})};vm.createContext(ui);vm.runInContext(box.filterWorkspace.toString(),ui);
 for(const page of ['issues','runs']) {
  const tabs=ui.h('nav'),content=ui.h('article'),side=ui.h('aside'),workspace=ui.filterWorkspace(tabs,[content],side,page+'-workspace');
  assert.equal(workspace.children.length,2);assert.equal(workspace.children[0].children[0],tabs);assert.equal(workspace.children[1],side);
  assert.equal(workspace.children[0].children[1].children[0],content);
 }
});

test('priority API default is high and medium and explicit filters survive paging',async()=>{
 const calls=[],adapter={upstreamIssues:async q=>{calls.push(q);return {issues:[],counts:{}};}};
 vm.createContext(adapter);vm.runInContext(await uiSource('issue-data.js'),adapter);
 await adapter.readIssuePage({before:12});await adapter.readIssuePage({priority:'low',after:4});
 assert.equal(calls[0].priority,'high,medium');assert.equal(calls[0].before,12);
 assert.equal(calls[1].priority,'low');assert.equal(calls[1].after,4);
});
