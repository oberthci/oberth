import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
function element(tag,attrs={}) {return {tag,attrs,style:{setProperty(k,v){this[k]=v;}},children:[],contains(node){return find(this,n=>n===node).length>0;},matches(selector){return selector.startsWith('.')?(this.attrs.class||'').split(' ').includes(selector.slice(1)):this.tag===selector;},querySelector(selector){return find(this,n=>n.matches?.(selector))[0]||null;},focus(){},setSelectionRange(start,end){this.selectionStart=start;this.selectionEnd=end;},setAttribute(k,v){this.attrs[k]=v;},listeners:{},addEventListener(name,fn){this.listeners[name]=fn;},append(...nodes){for(const node of nodes)if(typeof node==='object')node.parentElement=this;this.children.push(...nodes);},
 hasChildNodes(){return this.children.length>0;},
 remove(){if(this.parentElement)this.parentElement.children=this.parentElement.children.filter(n=>n!==this);this.parentElement=null;},
 insertBefore(node,before){node.remove();node.parentElement=this;this.children.splice(this.children.indexOf(before),0,node);},
 replaceChildren(...nodes){this.children=[];this.append(...nodes);},get firstChild(){return this.children[0];},get dataset(){return {key:this.attrs["data-key"]};},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}};}
const find=(node,p)=>[node,...(node.children||[]).filter(n=>typeof n==='object').flatMap(n=>find(n,p))].filter(p);
const cls=c=>n=>(n.attrs?.class||'').split(' ').includes(c)&&(c!=='ms-row'||!n.attrs.class.includes('priority-row'));
const source=uiSource;
async function screen(search='',{open=0,closed=2,state='open'}={}) {
 const milestones=[{id:7,title:'G11 <ready>',state,counts:{open,closed,views:{backlog:open,closed}}},{id:8,title:'G2',state:'open',counts:{open:1,closed:0,views:{backlog:1}}},{id:9,title:'G1',state:'open',counts:{open:1,closed:0,views:{backlog:1}}}];
 const box={URL,URLSearchParams,main:element('main'),document:{createElement:element},location:{search,href:'http://example.test/issues'},upstreamURL:p=>p,fullTime:v=>v,get:async()=>({}),replace:(n,c)=>n.replaceChildren(...c),empty:words=>{const el=element('div');el.append(...words);return el;},
  params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString(),history:{replaceState(_s,_t,url){box.location.search=new URL(url,'http://example.test').search;}}};
 box.updateListLinks=()=>{};box.history.pushState=(...args)=>box.history.replaceState(...args);
 box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;box.listFilterBar=(_view,tabs)=>tabs;vm.createContext(box);const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function h('),app.indexOf('\nfunction detail(')),box);
vm.runInContext(app.slice(app.indexOf('function time('), app.indexOf('function fullTimes(')), box);
 vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);
 for(const name of ['issue-data.js','issue-views.js','issues.js','milestones.js'])vm.runInContext(await source(name),box);box.readWorkspaceIssue=async id=>{const m=milestones.find(m=>m.id===Number(id));return {...m,milestone_summary:{counts:m?.counts}};};
 const reads=[];box.readIssuePage=async q=>{reads.push({...q});const issues=q.stale?[]:Array.from({length:q.state==='all'?open+closed:q.state==='closed'?closed:open},(_,i)=>box.workspaceIssue({id:20+i,title:'Delivered',state:q.state==='all'?(i<open?'open':'closed'):q.state||'open',milestone:7,updated_at:'2026-11-16T20:20:00Z'}));const panel=milestones.filter(m=>m.state===(q.milestone_state||'open')&&(q.milestone_state==='closed'||(q.view==='all'?m.counts.open:m.counts.views[q.view])>0)).sort((a,b)=>b.counts.open-a.counts.open||b.id-a.id);return {issues,milestones:panel,counts:{open,closed,views:{backlog:open,closed}},allCounts:{open:3,closed},unassigned:{},total:issues.length,offset:0};};
 const view={controller:new AbortController()};box.issuesScreen(view);await view.read();return {box,view,reads,nodes:p=>find(box.main,p)};
}
test('finished milestone defaults to Closed; explicit view wins and unrelated scope survives',async()=>{
 for(const state of ['open','closed']){
  const {box,nodes}=await screen('?milestone=7&query=Delivered&label=ready&repo=origin/team/api&upstreams=origin',{state});
  const q=new URLSearchParams(box.location.search);assert.equal(q.get('view'),state==='closed'?'closed':'all');assert.equal(q.get('milestone'),'7');assert.equal(q.get('query'),'Delivered');assert.equal(q.get('upstreams'),'origin');
  assert.equal(nodes(n=>n.attrs?.['aria-current']==='page')[0].textContent,state==='closed'?'Closed2':'Open0');assert.equal(nodes(n=>n.tag==='a'&&cls('row')(n)&&!cls('ms-row')(n)&&!cls('priority-row')(n)).length,state==='closed'?2:0);
 }
 assert.equal(new URLSearchParams((await screen('?milestone=7&view=all')).box.location.search).get('view'),'all');
});
test('milestone keeps selected rows clearable without extra title controls',async()=>{
 for(const open of [0,2]){
  const {nodes}=await screen('?milestone=7&view=all',{open});
  assert.equal(nodes(n=>n.tag==='h1').length,0);
  assert.equal(nodes(cls('issue-group')).length,0);
  assert.equal(nodes(n=>n.tag==='button'&&n.textContent==='Reset').length,0,'title contains only toggles and search');
 }
 const {nodes}=await screen('?view=working&hideIdle=false',{open:2});
 assert.ok(!nodes(cls('milestones'))[0].textContent.includes('Hide idle'));
 assert.equal(nodes(n=>n.tag==='input'&&cls('milestone-search')(n)).length,1);
 assert.equal(nodes(cls('ms-row')).length,0,'Working hides milestones without working issues');
});
test('milestone table sorts matching counts and hides unselected zeros',async()=>{
 const {nodes}=await screen('?view=all',{open:0,closed:0});
 assert.deepEqual(nodes(cls('ms-row')).map(n=>n.children[0].textContent),['G1','G2']);
 assert.equal(nodes(cls('ms-title'))[0].children.length,2);
 assert.equal(find(nodes(cls('milestones'))[0],cls('head')).length,0);

});
test('milestone comparison counts preserve matching scopes and selected zeros',async()=>{
 const a=await screen('?view=all'),b=await screen('?view=all&milestone=7');
 assert.equal(a.nodes(cls('ms-row')).length,2);assert.equal(b.nodes(cls('ms-row')).length,2,'panel contains only the server page; selected summary is independent');
 assert.equal(b.nodes(n=>cls('ms-row')(n)&&n.attrs['aria-current']==='true').length,0);
 const {nodes}=await screen('?milestone=7&view=closed&milestone_state=closed',{state:'closed'});assert.equal(nodes(n=>cls('ms-row')(n)&&n.children[0].textContent==='G11 <ready>').length,1);
 assert.equal(nodes(n=>n.tag==='option'&&n.attrs.selected===''&&n.attrs.value)[0].textContent,'G11 <ready> 2');
});
test('all-open columns and filters retain their own scope',async()=>{
 const {box,nodes}=await screen('?view=all',{open:2});assert.equal(nodes(cls('issue-group')).length,0);
 assert.deepEqual(nodes(cls('column-heading')).map(n=>n.textContent),['#','Issue','Repo','Status','Agent','Last activity']);
 const url=new URL(box.issueViewURL({query:'term',repo:'origin/team/api',before:9},{milestone:'7'}),'http://test');assert.equal(url.searchParams.get('milestone'),'7');assert.equal(url.searchParams.get('query'),'term');assert.equal(url.searchParams.has('before'),false);
});

test('all-open pages retain one bounded metadata read when active and stale do not overlap',async()=>{
 for(const search of ['?view=all','?view=all&before=42','?view=all&after=12']) {
  const {reads}=await screen(search,{open:2});assert.equal(reads.length,1);
  const q=new URLSearchParams(search);assert.equal(reads[0].before,q.get('before'));assert.equal(reads[0].after,q.get('after'));assert.equal(reads[0].limit,50);
 }
});

test('explicit filtered views start with one row of workspace metadata',async()=>{
 for(const view of ['working','idle','merged','blocked','review']){
  const {reads}=await screen('?view='+view,{open:2});assert.equal(reads[0].limit,1);
 }
});
test('unused search rules and empty copy are removed',async()=>{
 assert.doesNotMatch(await source('app.css'),/\.issue-search/);
 assert.doesNotMatch(await source('app.js'),/emptyIssues:|pastIssues:/);
});


test('explicit and cursored working snapshots select leases across statuses and retain one metadata read',async()=>{
 const {box,view,nodes}=await screen();box.vendorGlyph=()=>element('svg');
 const issues=[['review',false,7,true],['review',true,7,true],['',false,8,false],['',true,8,false]].map(([status,older,milestone,working],i)=>box.workspaceIssue({id:40-i,title:'Work',state:'open',view:working?'working':'idle',work_status:status,milestone,updated_at:older?'2026-11-01T20:20:00Z':'2026-11-16T20:20:00Z',lock:working?{owner:'worker',agent:'lane-'+i,host:'node',expires_at:'2026-11-16T21:20:00Z'}:null,last_worker:working?null:{owner:'previous',ended_at:'2026-11-01T20:20:00Z'}}));
 const counts={open:4,working:2,views:{working:2,idle:2},idle:2},milestones=[{id:7,title:'Review work',state:'open',counts:{open:2,working:2,views:{working:2},agents:2}},{id:8,title:'Other work',state:'open',counts:{open:2,idle:2,views:{idle:2}}}];
 const reads=[];
 box.readIssuePage=async q=>{
  reads.push(q);
  let selected=issues.filter(i=>(q.view!=='working'||i.lock)&&(!q.work_status||i.status===q.work_status));
  const total=selected.length;
  if(q.before)selected=selected.filter(i=>i.id<Number(q.before));
  selected=selected.slice(0,q.limit||50);
  return {issues:selected,total,offset:0,counts,allCounts:counts,milestones:milestones.filter(m=>m.counts.views[q.view]>0),unassigned:{},next_before:0,next_after:0};
 };
 box.location.search='?view=working';await view.read();
 assert.deepEqual(Array.from(view.listData.page.issues,i=>i.id),[40,39],'complete snapshot includes leased review and older rows, excludes ended claims');
 assert.equal(view.listData.page.total,2);assert.equal(reads.length,2,'explicit working starts rows and metadata together');
 assert.equal(nodes(n=>n.attrs?.['aria-current']==='page')[0].textContent,'Working2');
 assert.deepEqual(nodes(cls('ms-row')).map(n=>n.children[1].textContent),['0/2'],'Working shows progress for the matching milestone');
 reads.length=0;box.location.search='?view=working&before=99999';await view.read();
 assert.deepEqual(Array.from(view.listData.page.issues,i=>i.id),[40,39]);assert.equal(view.listData.page.total,2);
 assert.equal(reads.length,2);assert.ok(reads.some(q=>q.view==='working'&&!q.work_status),'cursored path must retain the working reader');
});

test('milestone navigation opens Closed only for a finished milestone',async()=>{
 const {box}=await screen('?view=all',{open:2});
 for (const milestone of [{state:'open',counts:{open:0,closed:2}},{state:'closed'}])
  assert.equal(new URL(box.milestoneURL({},7,milestone),'http://test').searchParams.get('view'),milestone.state==='closed'?'closed':'all');
 assert.equal(new URL(box.milestoneURL({},7,{state:'open',counts:{open:1}}),'http://test').searchParams.get('view'),'all');
});

test('multi-milestone screen keeps paging cursors while canonicalizing selected scopes',async()=>{
 for(const direction of ['before','after']) {
  const {reads}=await screen('?view=all&milestones=7,8&'+direction+'=42',{open:2});
  const selected=reads.find(q=>q.milestones==='7,8');assert.ok(selected);assert.equal(selected[direction],'42');
 }
});

test('narrow picker names each milestone with its workspace fraction',async()=>{
 const {box}=await screen('?view=all'),side=element('aside'),picker=element('select');
 box.paintIssueFilters(side,picker,element('select'),{milestones:[{id:7,title:'Release',state:'open',counts:{open:7,closed:30,views:{closed:30,merged:2,working:5}}}],unassigned:{}},{view:'all'});
 assert.equal(picker.children[0].textContent,'All milestones');
 assert.equal(picker.children[1].textContent,'Release 7');
});

test('Issue list owns exactly one online Agents link across metadata refreshes and milestone scopes',async()=>{
 for(const search of ['?view=all','?view=working','?milestone=7&view=all']){
  const {box,view,nodes}=await screen(search,{open:2});
  box.readIssuePage=async()=>({issues:[],milestones:[],counts:{},presence:{online:3,vendors:{chatgpt:3}}});
  for(let refresh=0;refresh<2;refresh++){
   await view.read();
   const links=nodes(n=>n.attrs?.href?.startsWith('/issues?agents=online'));
   assert.equal(links.length,1);
   assert.equal(links[0].textContent,'Agents3');
  }
 }
});



test('plain issue rows preserve server order through every view, scope, page and refresh',async()=>{
 const {box,view,nodes}=await screen('?view=all');
 const milestones=[{id:7,title:'Plan A',state:'open'},{id:8,title:'Plan B',state:'open'}];
 let ids=[91,83,77,69],seen=[];
 box.issueRow=issue=>element('a',{class:'row','data-key':String(issue.id)});
 box.readIssuePage=async q=>{seen.push(q);return {issues:ids.map((id,i)=>({id,milestone:[8,7,null,8][i]})),milestones,counts:{},unassigned:{},total:8,offset:q.before?4:0,next_before:69,next_after:q.before?61:0};};
 for(const name of ['all','working','review','closed','merged','blocked','idle','backlog'])for(const scope of ['','&milestone=7','&milestones=7,8']){
  for(const cursor of ['','&before=69','&after=61']){
   ids=cursor?[61,55,43,37]:[91,83,77,69];seen=[];
   box.location.search='?view='+name+scope+cursor;await view.read();
   assert.deepEqual(nodes(n=>n.tag==='a'&&cls('row')(n)&&!cls('ms-row')(n)&&!cls('priority-row')(n)).map(n=>Number(n.attrs['data-key'])),ids,'plain rows keep server order');
   assert.equal(nodes(cls('issue-group')).length,0,'no milestone headings between issues');
   if(cursor)assert.ok(seen.some(q=>q[cursor.includes('before')?'before':'after']));
   ids=[ids[2],ids[0],ids[3],ids[1]];await view.read();
   assert.deepEqual(nodes(n=>n.tag==='a'&&cls('row')(n)&&!cls('ms-row')(n)&&!cls('priority-row')(n)).map(n=>Number(n.attrs['data-key'])),ids,'refresh keeps the new server order');
  }
 }
});


test('milestone scopes clear while preserving every issue view',async()=>{
 const {box}=await screen('?view=all');
 const milestones=[{id:7,title:'Plan A',state:'open',counts:{open:2,views:{working:2}}},{id:8,title:'Plan B',state:'open',counts:{open:1,views:{working:1}}}];
 const page={milestones,counts:{},unassigned:{open:12,views:{working:12}}};
 for(const name of ['all','working','review','closed','merged','blocked','idle','backlog'])for(const scope of [{milestone:'7'},{milestones:'7,8'}]){
  const side=element('aside'),picker=element('select'),choice={view:name,before:'42',repo:'origin/team/api',...scope};
  box.paintIssueFilters(side,picker,element('select'),page,choice);
  assert.deepEqual(find(side,cls('ms-row')).map(n=>n.attrs['data-key']).sort(),['7','8'],'matching scopes and selected zeros are offered');
  assert.ok(picker.children.every(n=>n.attrs.title!=='No milestone'));
  const destination=box.milestoneSelection(choice,[],milestones);
  const q=new URL(destination,'http://test').searchParams;
  assert.equal(q.get('view'),name);assert.equal(q.get('repo'),choice.repo);
  for(const key of ['milestone','milestones','unassigned','before','after'])assert.equal(q.has(key),false,key);
 }
});
test('removed unassigned address opens the default list without an API filter',async()=>{
 for(const name of ['all','working','closed']){
  const {box,reads}=await screen('?view='+name+'&unassigned=true',{open:2});
  assert.ok(reads.every(q=>!Object.hasOwn(q,'unassigned')));
  const q=new URLSearchParams(box.location.search);
  assert.equal(q.get('view'),name);assert.equal(q.has('unassigned'),false);
 }
});
test('empty milestone filters keep title toggles and hide the unused picker',async()=>{
 const {box}=await screen('?view=all'),side=element('aside'),picker=element('select');
 box.paintIssueFilters(side,picker,element('select'),{milestones:[],counts:{}},{view:'all'});
 assert.equal(find(side,cls('head')).length,0,'empty milestone box has no frame');assert.equal(find(side,cls('priority-toggle')).length,3,'priority controls remain available');assert.equal(picker.hidden,true,'empty picker has no keyboard stop');
 box.paintIssueFilters(side,picker,element('select'),{milestones:[{id:7,title:'Plan',state:'open',counts:{open:1,views:{backlog:1}}}],counts:{}},{view:'all'});
 assert.equal(find(side,cls('head')).length,0);assert.equal(picker.hidden,false);
});

test('priority title toggles retain defaults and URL scope',async()=>{
 const {box,nodes,reads}=await screen('?view=all&repo=origin/team/api&label=ready&before=30',{open:2});
 const priorities=nodes(cls('priority-toggle'));
 assert.deepEqual(priorities.map(n=>[n.textContent,n.attrs['aria-pressed']]),[['High0','true'],['Medium0','true'],['Low0','false']]);
 for(const row of priorities){
  const q=new URL(row.attrs.href,'http://example.test').searchParams;
  assert.equal(q.get('repo'),'origin/team/api');assert.equal(q.get('label'),'ready');assert.equal(q.has('before'),false);
 }
 assert.equal(nodes(cls('priority-picker')).length,1);
 const low=await screen('?priority=low&view=all',{open:2});
 assert.deepEqual(low.nodes(cls('priority-toggle')).map(n=>n.attrs['aria-pressed']),['false','false','true']);
 const defaultOption=low.nodes(cls('priority-picker'))[0].children[0];
 const reset=new URL(defaultOption.attrs.value,'http://example.test').searchParams;
 assert.equal(reset.get('priority'),'high,medium');assert.equal(reset.has('before'),false);
 assert.equal(nodes(cls('priority-counts')).length,0,'no separate priority-count line');
});

test('priority page counts keep high and medium separate from low',async()=>{
 const {box,view,nodes}=await screen('?view=all');
 box.readIssuePage=async()=>({issues:[],milestones:[],counts:{open:6,high:1,medium:2,low:3},total:0,offset:0});
 await view.read();
 assert.equal(nodes(cls('priority-counts')).length,0,'no separate priority-count line');
 assert.deepEqual(nodes(cls('priority-toggle')).map(n=>n.textContent),['High1','Medium2','Low3']);
 assert.equal(nodes(cls('ms-title'))[0].children.length,2,'toggles and search stay in the title');
 const options=nodes(cls('priority-picker'))[0].children;
 assert.deepEqual(options.map(n=>n.textContent),['High + medium (3)','High (1)','Medium (2)','Low (3)','All priorities (6)']);
 assert.equal(new URL(options[0].attrs.value,'http://example.test').searchParams.get('priority'),'high,medium');
 assert.equal(options[0].attrs.selected,'');
});

test('milestones use two columns and one progress bar with a whole fraction',async()=>{
 for(const name of ['all','closed','review']) {
  const {nodes}=await screen('?view='+name,{open:2});
  assert.equal(nodes(n=>cls('head')(n)&&n.children.some(c=>c.textContent==='Milestone')).length,0);
  for(const row of nodes(cls('ms-row'))) {
   assert.equal(row.children.length,2,'name and progress are the only cells');
   assert.equal(find(row,cls('done-bar')).length,1);
   assert.equal(find(row,cls('ms-fraction')).length,1);
   assert.equal(find(row,cls('ms-count')).length,0,'no duplicate current-view count');
  }
 }
});





test('milestone title contains priority toggles and a search without headers or combobox',async()=>{
 const {nodes}=await screen('?view=all',{open:2});
 assert.equal(nodes(cls('priority-row')).length,0);
 assert.equal(nodes(n=>cls('head')(n)&&n.children.some(c=>c.textContent==='Milestone')).length,0);
 const toggles=nodes(cls('priority-toggle'));
 assert.deepEqual(toggles.map(n=>[n.textContent,n.attrs['aria-pressed']]),[['High0','true'],['Medium0','true'],['Low0','false']]);
 assert.equal(nodes(cls('milestone-title')).length,1);
 assert.equal(nodes(n=>n.tag==='input'&&cls('milestone-search')(n)).length,1);
});

test('milestone rows show whole progress, picker counts the active view, and a selected zero stays',async()=>{
 const {box}=await screen('?view=all');
 const counts={open:3,closed:2,views:{review:2,backlog:1,closed:2}};
 const page={milestones:[{id:1,title:'Example plan',state:'open',counts},{id:2,title:'Example parent',state:'open',counts},{id:3,title:'Empty',state:'open',counts:{open:0,closed:0,views:{}}}],counts:{high:1,medium:2}};
 // #2595: the bar shows done and in progress of the whole milestone in every view.
 for(const [view,count] of [['all','3'],['review','2'],['closed','2']]) {
  const side=element('aside'),picker=element('select');
  box.paintIssueFilters(side,picker,element('select'),page,{view,milestone:'3',priority:'high'});
  const rows=find(side,cls('ms-row'));
  assert.deepEqual(rows.map(n=>n.attrs['data-key']).sort(),['1','2','3']);
  assert.deepEqual(rows.map(n=>find(n,cls('ms-fraction'))[0].textContent).sort(),['0/0','2/5','2/5']);
  assert.deepEqual(picker.children.map(n=>n.textContent),['All milestones','Example plan '+count,'Example parent '+count,'Empty 0']);
  assert.deepEqual(find(rows.find(n=>n.attrs['data-key']==='1'),cls('done-bar'))[0].children.map(n=>n.attrs.class),['segment-done','segment-progress']);
  const q=new URL(rows[0].attrs.href,'http://example.test').searchParams;
  assert.equal(q.get('view'),view);assert.equal(q.get('priority'),'high');
 }
});

test('no matching milestones replaces the list with one whole empty line',async()=>{
 const {box}=await screen('?view=all');
 const side=element('aside'),picker=element('select');
 box.paintIssueFilters(side,picker,element('select'),{milestones:[],counts:{},workspace:{total:0,offset:0}},{view:'all'});
 assert.equal(find(side,cls('ms-row')).length,0);
 assert.equal(find(side,cls('milestone-empty'))[0].textContent,'No milestones match these filters');
 assert.equal(picker.hidden,true);
 assert.equal(find(side,cls('priority-toggle')).length,3,'filters remain reachable with no rows');
});



test('priority metadata follows explicit status and inferred Closed',async()=>{
 const {box,view,nodes}=await screen('?view=all',{open:0,state:'closed'});
 const read=box.readIssuePage,requests=[];
 box.readIssuePage=async(q,signal,workspace)=>{
  requests.push({q,workspace});
  const page=await read(q);
  return {...page,counts:{...page.counts,low:q.view==='closed'&&workspace?7:1}};
 };
 for(const name of ['all','review','working','closed']){
  requests.length=0;box.location.search='?view='+name;await view.read();
  assert.equal(requests.find(r=>r.workspace).q.view,name,'candidate counts use the active status');
 }
 requests.length=0;box.location.search='?milestone=7';await view.read();
 assert.ok(requests.some(r=>r.workspace&&r.q.view==='closed'),'inferred Closed reads its own candidates');
 assert.equal(nodes(n=>n.attrs?.['data-key']==='priority-low')[0].textContent,'Low7');
});

test('panel renders the server page in server order and exposes independent cursors',async()=>{
 const {box}=await screen('?view=all');
 const side=element('aside'),picker=element('select'),page={milestones:[{id:7,title:'First by due date',state:'open',counts:{open:1}},{id:8,title:'Second by due date',state:'open',counts:{open:8}}],counts:{},workspace:{total:42,offset:20,before:8,after:7}};
 box.paintIssueFilters(side,picker,element('select'),page,{view:'all',before:'900',milestone_before:'44',milestone_query:'phase'});
 assert.deepEqual(find(side,cls('ms-row')).map(n=>n.attrs['data-key']),['7','8']);
 const pages=find(side,n=>n.attrs?.['aria-label']==='Milestone pages')[0];assert.ok(pages);
 const links=find(pages,n=>n.tag==='a');assert.equal(links.length,2);
 const newer=new URL(links[0].attrs.href,'http://test').searchParams,older=new URL(links[1].attrs.href,'http://test').searchParams;
 assert.equal(newer.get('milestone_after'),'7');assert.equal(newer.has('milestone_before'),false);
 assert.equal(older.get('milestone_before'),'8');assert.equal(older.get('before'),'900');assert.equal(older.get('milestone_query'),'phase');
});
test('one selected milestone has an independent complete summary and a share link',async()=>{
 const {box,view,nodes}=await screen('?view=all');
 box.readWorkspaceIssue=async()=>box.workspaceIssue({id:7,title:'Release readiness',body:'First line\nSecond line\nThird line\nFourth line',due:'2027-01-19',kind:'milestone',milestone_summary:{counts:{open:3,closed:2}}});
 box.location.search='?view=all&milestone=7&milestone_before=55&milestone_query=other';await view.read();
 const summary=nodes(cls('milestone-summary'))[0];assert.ok(summary);assert.match(summary.textContent,/Release readiness/);assert.match(summary.textContent,/2027-01-19/);assert.match(summary.textContent,/3 open/);assert.match(summary.textContent,/2 closed/);
 assert.ok(find(summary,n=>n.tag==='details').length);assert.ok(find(summary,n=>n.tag==='button'&&n.textContent==='Copy link').length);
 box.location.search='?view=all&milestones=7,8';await view.read();assert.equal(nodes(cls('milestone-summary')).length,0);
});

test('shared list filters reset panel cursors while issue paging remains independent',async()=>{
 const {box}=await screen('?view=all');
 const choice={view:'all',milestone_before:8,milestone_query:'phase',before:900};
 for(const patch of [{view:'review'},{priority:'low'},{repo:'origin/team/api'},{label:'ready'}]){
  const q=new URL(box.issueViewURL(choice,patch),'http://test').searchParams;assert.equal(q.has('milestone_before'),false);assert.equal(q.get('milestone_query'),'phase');
 }
 const q=new URL(box.issueViewURL(choice,{milestone:7}),'http://test').searchParams;assert.equal(q.get('milestone_before'),'8');
});

test('inferred Closed uses the closed panel page as well as closed issue rows',async()=>{
 const {box,nodes}=await screen('?milestone=7',{open:0,closed:2,state:'closed'});
 assert.equal(new URLSearchParams(box.location.search).get('view'),'closed');
 assert.equal(nodes(cls('ms-row')).length,0);
 assert.match(nodes(cls('milestone-summary'))[0].textContent,/2 closed/);
});

test('long single-paragraph intent stays behind More without losing text',async()=>{
 const {box}=await screen('?view=all');
 for(const body of ['Prepare installation and recovery before the release demonstration. '.repeat(14),'a'.repeat(179)+'🚀 Confirm the final checklist.']) {
  const summary=box.milestoneSummary({id:7,title:'Example release',body});
  const details=find(summary,n=>n.tag==='details')[0];assert.ok(details,'a long paragraph needs More');
  const parts=find(summary,cls('milestone-intent'));assert.equal(parts.length,2);
  assert.equal(parts.map(n=>n.textContent).join(''),body);
  assert.ok(parts[0].textContent.length<body.length);
  assert.ok(!/[\uD800-\uDFFF]/u.test(parts[0].textContent),'preview must not split a Unicode code point');
 }
});

test('archived milestones with no open issues use Closed counts and links on every tab',async()=>{
 for(const view of ['all','working','review','blocked','idle','merged','backlog','closed']) {
  const {box,nodes}=await screen('?view='+view+'&milestone_state=closed&priority=high&repo=origin/team/api&before=42',{open:0,closed:3,state:'closed'});
  const rows=nodes(cls('ms-row'));
  assert.deepEqual(rows.map(n=>n.attrs['data-key']),['7'],view);
  assert.equal(find(rows[0],cls('ms-fraction'))[0].textContent,'3/3',view);
  assert.ok(!cls('quiet')(rows[0]),view);
  const checkLink=path=>{
   const q=new URL(path,'http://test').searchParams;
   assert.equal(q.get('view'),'closed');assert.equal(q.get('milestone'),'7');
   assert.equal(q.get('priority'),'high');assert.equal(q.get('repo'),'origin/team/api');
   assert.equal(q.has('before'),false);
  };
  checkLink(rows[0].attrs.href);
  checkLink(nodes(n=>n.tag==='option'&&n.textContent==='G11 <ready> 3')[0].attrs.value);
  let destination;box.navigate=path=>{destination=path;};
  rows[0].listeners.click({button:0,preventDefault(){},stopPropagation(){}});checkLink(destination);
  rows[0].listeners.keydown({key:' ',preventDefault(){}});checkLink(destination);
  assert.equal(new URLSearchParams(box.location.search).get('view'),view,'panel leaves the issue tab unchanged');
 }
});

test('milestone rows and detail show the same closed fraction',async()=>{
 const {box,nodes}=await screen('?view=all',{open:3,closed:2});
 assert.equal(find(nodes(cls('ms-row')).find(n=>n.attrs['data-key']==='7'),cls('ms-fraction'))[0].textContent,'2/5');
 assert.equal(box.milestoneCount({views:{closed:2,backlog:3}}),'2/5');
});
test('off-page selected picker counts follow list filters and preserve the complete summary',async()=>{
 const {box}=await screen('?view=all');
 const selected={id:7,title:'Selected plan',state:'open',counts:{open:9,closed:8,views:{review:7,closed:8}}};
 for(const [view,state,count] of [['all','open',0],['review','open',2],['closed','open',1],['review','closed',1]]) {
  const side=element('aside'),picker=element('select');
  const open=view==='all'?0:2;
  const page={milestones:[],counts:{open,closed:1,views:{review:open,closed:1}},selectedMilestone:selected};
  box.paintIssueFilters(side,picker,element('select'),page,{view,milestone_state:state,milestone:'7',priority:'high'});
  assert.equal(picker.children.find(n=>n.attrs.selected==='').textContent,'Selected plan '+count);
  assert.equal(picker.hidden,false);assert.equal(find(side,cls('ms-row')).length,0);
  assert.equal(selected.counts.open,9,'the independent detail summary keeps its complete count');
 }
});
test('an open milestone stays on Open when the active priority has no matching open issues',async()=>{
 const {box}=await screen('?milestone=7&priority=high',{open:0,closed:2,state:'open'});
 assert.equal(new URLSearchParams(box.location.search).get('view'),'all');
 assert.equal(box.milestoneDefaultView({state:'open',counts:{open:0}}),'all');
 assert.equal(box.milestoneDefaultView({state:'closed',counts:{open:4}}),'closed');
});
test('clearing an archived milestone preserves the current view and kind for links and gestures',async()=>{
 const {box,nodes}=await screen('?view=review&kind=manual&milestone=7&milestone_state=closed&priority=low&repo=origin/team/api&before=42',{open:0,closed:2,state:'closed'});
 const row=nodes(cls('ms-row')).find(n=>n.attrs['data-key']==='7');
 const checkLink=path=>{const q=new URL(path,'http://test').searchParams;assert.equal(q.get('view'),'review');assert.equal(q.get('kind'),'manual');assert.equal(q.get('priority'),'low');assert.equal(q.get('repo'),'origin/team/api');assert.equal(q.has('milestone'),false);assert.equal(q.has('before'),false);};
 checkLink(row.attrs.href);
 let destination;box.navigate=path=>{destination=path;};
 row.listeners.click({button:0,preventDefault(){},stopPropagation(){}});checkLink(destination);
 row.listeners.keydown({key:' ',preventDefault(){}});checkLink(destination);
 checkLink(nodes(n=>n.tag==='option'&&n.textContent==='All milestones')[0].attrs.value);
});
test('Archived retains empty and filtered-zero milestones and still honors name search',async()=>{
 const {box,nodes}=await screen('?view=all&milestone_state=closed',{open:0,closed:0,state:'closed'});
 const row=nodes(cls('ms-row')).find(n=>n.attrs['data-key']==='7');
 assert.ok(row,'zero matching closed issues must not hide an archived milestone');
 assert.equal(find(row,cls('ms-fraction'))[0].textContent,'0/0');assert.ok(cls('quiet')(row));
 assert.equal(new URL(row.attrs.href,'http://test').searchParams.get('view'),'closed');
 assert.equal(new URL(nodes(cls('milestone-archive'))[0].attrs.href,'http://test').searchParams.has('milestone_state'),false,'Open link leaves the archived panel');
});
test('agent rows stay direct siblings through every tenth row and yield only between fifty-row slices',async()=>{
 const {box}=await screen('?view=all');box.main.replaceChildren();let yields=0;
 box.vendorGlyph=()=>element('span');box.requestAnimationFrame=fn=>{yields++;fn();};
 box.readIssuePage=async()=>({counts:{},agents:{rows:Array.from({length:53},(_,i)=>({agent:'Example '+i,vendor:'other',state:'connected'}))}});
 const view={controller:new AbortController()};box.agentsScreen(view);await view.read();
 const list=find(box.main,cls('agents-list'))[0],rows=find(list,cls('online-agent'));
 assert.equal(rows.length,53);assert.equal(yields,1);
 assert.equal(find(list,cls('agents-batch')).length,0,'batch wrappers suppress each tenth divider');
 assert.equal(list.children.length,54);assert.ok(rows.every(row=>list.children.includes(row)));
});

test('empty issue scope is absent and active scope survives then removes on refresh',async()=>{
 const {box,view,nodes}=await screen('?view=all');
 assert.equal(nodes(cls('issue-scope')).length,0);
 box.location.search='?view=all&label=ready&repo=origin/team/api';await view.read();
 assert.equal(nodes(cls('issue-scope')).length,1);
 assert.equal(nodes(cls('issue-filter')).length,2);
 box.location.search='?view=all';await view.read();
 assert.equal(nodes(cls('issue-scope')).length,0);
});
