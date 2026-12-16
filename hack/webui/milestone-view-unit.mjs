import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
function element(tag,attrs={}) {return {tag,attrs,style:{setProperty(k,v){this[k]=v;}},children:[],setAttribute(k,v){this.attrs[k]=v;},listeners:{},addEventListener(name,fn){this.listeners[name]=fn;},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;},get firstChild(){return this.children[0];},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}};}
const find=(node,p)=>[node,...(node.children||[]).filter(n=>typeof n==='object').flatMap(n=>find(n,p))].filter(p);
const cls=c=>n=>(n.attrs?.class||'').split(' ').includes(c)&&(c!=='ms-row'||!n.attrs.class.includes('priority-row'));
const source=uiSource;
async function screen(search='',{open=0,closed=2,state='open'}={}) {
 const milestones=[{id:7,title:'G11 <ready>',state,counts:{open,closed,views:{backlog:open,closed}}},{id:8,title:'G2',state:'open',counts:{open:1,closed:0}},{id:9,title:'G1',state:'open',counts:{open:1,closed:0}}];
 const box={URL,URLSearchParams,main:element('main'),document:{createElement:element},location:{search,href:'http://example.test/issues'},upstreamURL:p=>p,fullTime:v=>v,get:async()=>({}),replace:(n,c)=>n.replaceChildren(...c),empty:words=>{const el=element('div');el.append(...words);return el;},
  params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString(),history:{replaceState(_s,_t,url){box.location.search=new URL(url,'http://example.test').search;}}};
 box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;box.listFilterBar=(_view,tabs)=>tabs;vm.createContext(box);const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function h('),app.indexOf('\nfunction detail(')),box);
vm.runInContext(app.slice(app.indexOf('function time('), app.indexOf('function fullTimes(')), box);
 vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);
 for(const name of ['issue-data.js','issue-views.js','issues.js','milestones.js'])vm.runInContext(await source(name),box);
 const reads=[];box.readIssuePage=async q=>{reads.push({...q});const issues=q.stale?[]:Array.from({length:q.state==='all'?open+closed:q.state==='closed'?closed:open},(_,i)=>box.workspaceIssue({id:20+i,title:'Delivered',state:q.state==='all'?(i<open?'open':'closed'):q.state||'open',milestone:7,updated_at:'2026-11-16T20:20:00Z'}));return {issues,milestones,counts:{open,closed,views:{backlog:open,closed}},allCounts:{open:3,closed},unassigned:{},total:issues.length,offset:0};};
 const view={controller:new AbortController()};box.issuesScreen(view);await view.read();return {box,view,reads,nodes:p=>find(box.main,p)};
}
test('finished milestone defaults to Closed; explicit view wins and unrelated scope survives',async()=>{
 for(const state of ['open','closed']){
  const {box,nodes}=await screen('?milestone=7&query=Delivered&label=ready&repo=origin/team/api&upstreams=origin',{state});
  const q=new URLSearchParams(box.location.search);assert.equal(q.get('view'),'closed');assert.equal(q.get('milestone'),'7');assert.equal(q.get('query'),'Delivered');assert.equal(q.get('upstreams'),'origin');
  assert.equal(nodes(n=>n.attrs?.['aria-current']==='page')[0].textContent,'Closed2');assert.equal(nodes(n=>n.tag==='a'&&cls('row')(n)&&!cls('ms-row')(n)&&!cls('priority-row')(n)).length,2);
 }
 assert.equal(new URLSearchParams((await screen('?milestone=7&view=all')).box.location.search).get('view'),'all');
});
test('milestone keeps its sidebar bar and Reset without list headings',async()=>{
 for(const open of [0,2]){
  const {nodes}=await screen('?milestone=7&view=all',{open});
  assert.equal(nodes(n=>n.tag==='h1').length,0);
  assert.equal(nodes(cls('issue-group')).length,0);
  assert.equal(nodes(n=>n.tag==='button'&&n.textContent==='Reset').length,1);
 }
 const {nodes}=await screen('?view=working&hideIdle=false',{open:2});
 assert.ok(!nodes(cls('milestones'))[0].textContent.includes('Hide idle'));
 assert.equal(nodes(n=>n.tag==='input').length,0);
 assert.equal(nodes(cls('ms-row')).length,3,'Working keeps every milestone visible');
});
test('one milestone table sorts counts then naturally and dims zeros',async()=>{
 const {nodes}=await screen('?view=all',{open:0,closed:0});
 assert.deepEqual(nodes(cls('ms-row')).map(n=>n.children[0].textContent),['G1','G2','G11 <ready>']);
 assert.equal(nodes(cls('ms-title'))[0].textContent,'Milestones');assert.equal(find(nodes(cls('milestones'))[0],cls('head'))[0].textContent,'MilestoneProgress');
 const zero=nodes(cls('ms-row'))[2];assert.ok(cls('quiet')(zero));assert.equal(zero.children.length,2);assert.equal(zero.children[1].textContent,'0/0');
});
test('milestone comparison counts ignore scope, selected row is marked, closed scope remains in both panel and picker',async()=>{
 const a=await screen('?view=all'),b=await screen('?view=all&milestone=7');
 assert.deepEqual(a.nodes(cls('ms-row')).map(n=>n.children[1].textContent),b.nodes(cls('ms-row')).map(n=>n.children[1].textContent));
 assert.equal(b.nodes(n=>cls('ms-row')(n)&&n.attrs['aria-current']==='true').length,1);
 const {nodes}=await screen('?milestone=7&view=closed',{state:'closed'});assert.equal(nodes(n=>cls('ms-row')(n)&&n.children[0].textContent==='G11 <ready>').length,1);
 assert.equal(nodes(n=>n.tag==='option'&&n.attrs.selected===''&&n.attrs.value)[0].textContent,'G11 <ready> 2/2');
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
  return {issues:selected,total,offset:0,counts,allCounts:counts,milestones,unassigned:{},next_before:0,next_after:0};
 };
 box.location.search='?view=working';await view.read();
 assert.deepEqual(Array.from(view.listData.page.issues,i=>i.id),[40,39],'complete snapshot includes leased review and older rows, excludes ended claims');
 assert.equal(view.listData.page.total,2);assert.equal(reads.length,2,'explicit working starts rows and metadata together');
 assert.equal(nodes(n=>n.attrs?.['aria-current']==='page')[0].textContent,'Working2');
 assert.deepEqual(nodes(cls('ms-row')).map(n=>n.children[1].textContent),['0/2','0/2'],'Working keeps complete milestone progress for every milestone');
 reads.length=0;box.location.search='?view=working&before=99999';await view.read();
 assert.deepEqual(Array.from(view.listData.page.issues,i=>i.id),[40,39]);assert.equal(view.listData.page.total,2);
 assert.equal(reads.length,2);assert.ok(reads.some(q=>q.view==='working'&&!q.work_status),'cursored path must retain the working reader');
});

test('milestone navigation opens Closed only for a finished milestone',async()=>{
 const {box}=await screen('?view=all',{open:2});
 for (const milestone of [{state:'open',counts:{open:0,closed:2}},{state:'closed'}])
  assert.equal(new URL(box.milestoneURL({},7,milestone),'http://test').searchParams.get('view'),'closed');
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
 box.paintIssueFilters(side,picker,element('select'),{milestones:[{id:7,title:'Release',state:'open',counts:{open:37,views:{closed:30,merged:2,working:5}}}],unassigned:{}},{view:'all'});
 assert.equal(picker.children[0].textContent,'All milestones');
 assert.equal(picker.children[1].textContent,'Release 30/37');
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

test('equal-count milestones sort by the visible short name naturally',async()=>{
 const {box}=await screen('?view=all');
 const items=[{id:1,title:'A hidden name',short_title:'Plan 11'}, {id:2,title:'Z hidden name',short_title:'Plan 2'}, {id:3,title:'Plan 1'}].map(i=>({...i,state:'open',counts:{open:1}}));
 assert.deepEqual(Array.from(box.viewMilestones({milestones:items},{view:'all'}),i=>i.id),[3,2,1]);
 items[0].counts.open=2;
 assert.deepEqual(Array.from(box.viewMilestones({milestones:items},{view:'all'}),i=>i.id),[1,3,2]);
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


test('milestone filters offer only milestones and Reset preserves every view',async()=>{
 const {box}=await screen('?view=all');
 const milestones=[{id:7,title:'Plan A',state:'open',counts:{open:2,views:{working:2}}},{id:8,title:'Plan B',state:'open',counts:{open:1,views:{working:1}}}];
 const page={milestones,counts:{},unassigned:{open:12,views:{working:12}}};
 for(const name of ['all','working','review','closed','merged','blocked','idle','backlog'])for(const scope of [{milestone:'7'},{milestones:'7,8'}]){
  const side=element('aside'),picker=element('select'),choice={view:name,before:'42',repo:'origin/team/api',...scope};
  box.paintIssueFilters(side,picker,element('select'),page,choice);
  assert.deepEqual(find(side,cls('ms-row')).map(n=>n.attrs['data-key']).sort(),['7','8'],'only milestone scopes are offered');
  assert.ok(picker.children.every(n=>n.attrs.title!=='No milestone'));
  let destination;box.navigate=url=>{destination=url;};
  find(side,n=>n.tag==='button'&&n.textContent==='Reset')[0].listeners.click();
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
test('empty milestone filters hide their frame and picker and can reappear',async()=>{
 const {box}=await screen('?view=all'),side=element('aside'),picker=element('select');
 box.paintIssueFilters(side,picker,element('select'),{milestones:[],counts:{}},{view:'all'});
 assert.equal(find(side,cls('head')).length,0,'empty milestone box has no frame');assert.equal(find(side,cls('priority-row')).length,3,'priority controls remain available');assert.equal(picker.hidden,true,'empty picker has no keyboard stop');
 box.paintIssueFilters(side,picker,element('select'),{milestones:[{id:7,title:'Plan',state:'open'}],counts:{}},{view:'all'});
 assert.equal(find(side,cls('head')).length,1);assert.equal(picker.hidden,false);
});

test('priority defaults, URL scope and Reset use the existing filter panel',async()=>{
 const {box,nodes,reads}=await screen('?view=all&repo=origin/team/api&label=ready&before=30',{open:2});
 const priorities=nodes(cls('priority-row'));
 assert.deepEqual(priorities.map(n=>[n.textContent,n.attrs['aria-pressed']]),[['High0','true'],['Medium0','true'],['Low0','false']]);
 for(const row of priorities){
  const q=new URL(row.attrs.href,'http://example.test').searchParams;
  assert.equal(q.get('repo'),'origin/team/api');assert.equal(q.get('label'),'ready');assert.equal(q.has('before'),false);
 }
 assert.equal(nodes(cls('priority-picker')).length,1);
 const low=await screen('?priority=low&view=all',{open:2});
 assert.deepEqual(low.nodes(cls('priority-row')).map(n=>n.attrs['aria-pressed']),['false','false','true']);
 const resets=low.nodes(n=>n.tag==='button'&&n.textContent==='Reset');assert.equal(resets.length,1);
 let destination;low.box.navigate=url=>{destination=url;};resets[0].listeners.click();
 const reset=new URL(destination,'http://example.test').searchParams;
 assert.equal(reset.has('priority'),false);assert.equal(reset.has('before'),false);
 assert.equal(nodes(cls('priority-counts')).length,0,'no separate priority-count line');
});

test('priority page counts keep high and medium separate from low',async()=>{
 const {box,view,nodes}=await screen('?view=all');
 box.readIssuePage=async()=>({issues:[],milestones:[],counts:{open:6,high:1,medium:2,low:3},total:0,offset:0});
 await view.read();
 assert.equal(nodes(cls('priority-counts')).length,0,'no separate priority-count line');
 assert.deepEqual(nodes(cls('priority-row')).map(n=>n.textContent),['High1','Medium2','Low3']);
 assert.deepEqual(nodes(cls('ms-title')).map(n=>n.textContent),['Priority'],'no empty milestone headings beside priority');
 const options=nodes(cls('priority-picker'))[0].children;
 assert.deepEqual(options.map(n=>n.textContent),['High + medium (3)','High (1)','Medium (2)','Low (3)','All priorities (6)']);
 assert.equal(new URL(options[0].attrs.value,'http://example.test').searchParams.get('priority'),'high,medium');
 assert.equal(options[0].attrs.selected,'');
});

test('milestones use two columns and one progress bar with a whole fraction',async()=>{
 for(const name of ['all','closed','review']) {
  const {nodes}=await screen('?view='+name,{open:2});
  const head=nodes(n=>cls('head')(n)&&n.children.some(c=>c.textContent==='Milestone'))[0];
  assert.deepEqual(head.children.map(n=>n.textContent),['Milestone','Progress']);
  for(const row of nodes(cls('ms-row'))) {
   assert.equal(row.children.length,2,'name and progress are the only cells');
   assert.equal(find(row,cls('done-bar')).length,1);
   assert.equal(find(row,cls('ms-fraction')).length,1);
   assert.equal(find(row,cls('ms-count')).length,0,'no duplicate current-view count');
  }
 }
});

test('unfinished milestones sort by open issues before finished names regardless of view',async()=>{
 const {box}=await screen('?view=all');
 const milestones=[
  {id:1,title:'Completed 11',counts:{open:0,closed:3}},
  {id:2,title:'Plan 11',counts:{open:2,closed:4}},
  {id:3,title:'Plan 2',counts:{open:2,closed:1}},
  {id:4,title:'Busy plan',counts:{open:7,closed:0}},
  {id:5,title:'Completed 2',counts:{open:0,closed:9}}
 ].map(m=>({...m,state:'open'}));
 for(const view of ['all','closed','review','blocked'])
  assert.deepEqual(Array.from(box.viewMilestones({milestones},{view}),m=>m.id),[4,3,2,5,1]);
});

test('all milestones remain visible and all-closed rows sort by their latest child closure',async()=>{
 const {box}=await screen();
 const milestones=[
  {id:1,title:'Old completed plan',state:'closed',counts:{open:0,closed:3},last_closed_at:'2026-11-10T12:00:00Z',updated_at:'2026-12-01T12:00:00Z'},
  {id:2,title:'Z recent plan',state:'open',counts:{open:0,closed:2},last_closed_at:'2026-11-12T12:00:00Z'},
  {id:3,title:'Plan 2',state:'closed',counts:{open:2,closed:1}},
  {id:4,title:'Plan 11',state:'open',counts:{open:2,closed:0}},
  {id:5,title:'Big plan',state:'open',counts:{open:7,closed:0}},
  {id:6,title:'Empty closed plan',state:'closed',counts:{open:0,closed:0},closed_at:'2026-11-11T12:00:00Z'}
 ];
 for(const view of ['all','working','closed','review'])
  assert.deepEqual(Array.from(box.viewMilestones({milestones},{view}),m=>m.id),[5,3,4,2,6,1]);
});
