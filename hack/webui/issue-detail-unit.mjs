import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=uiSource;
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(n=>n!=null),append(...nodes){this.children.push(...nodes.flat(Infinity).filter(n=>n!=null));},replaceChildren(...nodes){this.children=nodes.flat(Infinity).filter(n=>n!=null);},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}});
const walk=n=>n&&typeof n==='object'?[n,...n.children.flatMap(walk)]:[];
async function context(activityLimit){const box={h,URLSearchParams,Date,main:h('main'),location:{search:''},params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null)).toString(),statusGlossary:{},tabGlossary:()=>null,time:String,fullTime:String,refName:String,visibleIssue:()=>true,document:{addEventListener(){},createDocumentFragment:()=>h('fragment')}};vm.createContext(box);const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);for(const file of ['list-filter.js','issue-data.js','issue-views.js','issues.js'])vm.runInContext(await source(file,{activityLimit}),box);return box;}
test('removed detail helpers have no surviving definitions or styles',async()=>{
 for(const file of ['issues.js','milestones.js'])assert.doesNotMatch(await source(file),/function (lockLine|milestoneTitle|milestoneName)\(/);
 assert.doesNotMatch(await source('issues.css'),/\.milestone-parent/);
});
test('Idle worked and left times agree with the detail lease when the list end is late', async () => {
 const box = await context();
 const acquired_at = '2026-12-09T09:00:00Z', expires_at = '2026-12-09T10:00:00Z';
 const now = Date.parse('2026-12-20T10:00:00Z');
 vm.runInContext(`Date = {parse: Date.parse, now: () => ${now}}`,box);
 box.vendorGlyph = () => h('svg');
 for (const [view, ended_at, left, worked] of [
  ['merged','2026-12-20T10:00:00Z',expires_at,3600],
  ['idle',undefined,expires_at,3600],
  ['review','2026-12-09T09:20:00Z','2026-12-09T09:20:00Z',1200]
 ]) {
  const worker = {agent:'builder', acquired_at, expires_at};
  const issue = {view, last_worker:{...worker, ended_at}, updated_at:'2026-12-20T10:00:00Z'};
  const row = box.listIssue(issue);
  const detail = box.holder(box.workspaceIssue({...issue,last_worker:{...worker,ended_at:left}}),now);
  const age = walk(detail).find(node => node.attrs.class==='holder-age muted').textContent;
  assert.equal(row.idleSince,left,view);
  assert.equal(row.workedSeconds,worked,view);
  assert.equal(age,', '+box.span(now-Date.parse(row.idleSince)),view);
 }
});

test('the issue list and detail use the same label for each issue state', async () => {
 const box = await context();
 box.badge = (tone,label) => h('span',{},label);
 const state = {query:{view:'open'}};
 const listBadge = box.issueColumns(state).find(([name])=>name==='State')[2];
 for (const [view, label] of [
  ['working','In progress'], ['review','Idle'], ['blocked','Idle'], ['waiting','Idle'], ['idle','Idle'],
  ['merged','Idle'], ['backlog','Not started'], ['closed','Closed'], [undefined,'Not started']
 ]) {
  const issue = {view, state:view==='closed'?'closed':'open'};
  assert.equal(listBadge(box.listIssue(issue)).textContent,label,view);
  assert.equal(box.workChip(box.workspaceIssue(issue).status).textContent,label,view);
 }
 const issue = {state:'closed'};
 assert.equal(listBadge(box.listIssue(issue)).textContent,'Closed');
 assert.equal(box.workChip(box.workspaceIssue(issue).status).textContent,'Closed');
 assert.equal(box.workChip('backlog').textContent,'Not started');
 for (const result of ['passed','merged','released']) assert.equal(box.workChip(result).textContent,result);
});
test('waiting and aggregate reasons stay beside their facts on both tabs',async()=>{
 for(const tab of ['description','activity']){
  const box=await context();box.location.search='?tab='+tab;
  box.readWorkspaceIssue=async id=>box.workspaceIssue(id===7?{id:7,title:'Example plan',kind:'milestone'}:{id:42,title:'Task',body:'Body',kind:'manual',state:'open',work_status:'waiting',waiting_reason:'waiting for a review',waiting_detail:'Full waiting detail',milestones:[7],milestone_summary_reason:'Milestone progress unavailable'});
  const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  const nodes=walk(box.main);
  const fact=nodes.find(n=>n.attrs.class==='row ms-row page-fact'&&n.children[0]?.textContent==='Status');
  const side=nodes.find(n=>n.tag==='aside'),reason=side.children[side.children.indexOf(fact)+1];assert.equal(reason.attrs.class,'fact-reason');assert.equal(reason.textContent,'waiting for a review');
  assert.equal(nodes.filter(n=>n.attrs.class==='fact-reason'&&n.textContent==='Milestone progress unavailable').length,1);
  const milestone=nodes.find(n=>n.attrs.class==='row ms-row page-fact'&&n.children[0]?.textContent==='Milestone');assert.match(milestone.textContent,/Example plan/);
  const body=nodes.find(n=>n.attrs.class==='issue-tab-body');assert.doesNotMatch(body.textContent,/waiting for a review/);if(tab==='description')assert.match(body.textContent,/Full waiting detail/);
 }
});
test('Activity page 3 identifies the latest 50 window and offers branch history, not a false Older end',async()=>{
 for(const linked of [true,false]){
  const box=await context();const issue=box.workspaceIssue({id:42,repo:linked?'origin/team/api':'',branch:linked?'fix/42':'',activity:Array.from({length:60},(_,i)=>({time:'2026-12-11T12:00:00Z',kind:'run',summary:'Run '+i,status:'passed',run_id:'run-'+i}))});
  const section=box.issueActivity(issue,new URLSearchParams('tab=activity&activity_page=3')),nodes=walk(section),pages=nodes.find(n=>n.attrs.class==='pages');
  assert.equal(pages.children[0].textContent,'41-50 of latest 50');assert.equal(pages.children.at(-1).textContent,linked?'Branch runs':'Window end');
  if(linked){assert.equal(pages.children.at(-1).attrs['aria-keyshortcuts'],null);const url=new URL(pages.children.at(-1).attrs.href,'http://test');assert.equal(url.pathname,'/runs');assert.equal(url.searchParams.get('q'),'repo:origin/team/api branch:fix/42');}
  assert.deepEqual(nodes.filter(n=>n.attrs.class==='row issue-event').map(n=>n.attrs.href),Array.from({length:10},(_,i)=>'/runs/run-'+(40+i)));
 }
});

test('milestone detail renders its own summary title and progress',async()=>{
 const box=await context();box.milestoneCount=()=>"1/2";
 box.readWorkspaceIssue=async()=>box.workspaceIssue({id:42,title:'Plan',kind:'milestone',milestone_summary:{id:42,title:'Plan',counts:{open:1,closed:1}}});
 const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
 const fact=walk(box.main).find(n=>n.attrs.class==='row ms-row page-fact'&&n.children[0]?.textContent==='Milestone');
 assert.match(fact.textContent,/Plan1\/2/);assert.equal(walk(fact).find(n=>n.tag==='a').attrs.href,'/issues?q=milestone%3A%2342');
});

test('Activity adapter and window use one supplied limit and terminal links have no arrow shortcut',async()=>{
 const box=await context(3);
 const issue=box.workspaceIssue({id:42,repo:'origin/team/api',branch:'fix/42',activity:Array.from({length:6},(_,i)=>({time:'2026-12-11T12:00:00Z',kind:'run',summary:'Run '+i,status:'passed',run_id:'run-'+i}))});
 assert.equal(issue.activityRows.length,3);
 const pages=walk(box.issueActivity(issue,new URLSearchParams())).find(n=>n.attrs.class==='pages');
 assert.equal(pages.children[0].textContent,'1-3 of latest 3');assert.equal(pages.children.at(-1).textContent,'Branch runs');assert.equal(pages.children.at(-1).attrs['aria-keyshortcuts'],null);
});
test('Delivery is a separate fact, with release-version only for released',async()=>{
 for(const delivery of ['released','merged','unknown']){
  const box=await context();box.readWorkspaceIssue=async()=>box.workspaceIssue({id:42,title:'Task',repo:'origin/oberthci/oberth',branch:'codex/rw-uidetail-2328-2329',delivery,released_in:'refs/tags/v0.30.46'});
  const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  const facts=walk(box.main).filter(n=>n.attrs.class==='row ms-row page-fact'),code=facts.find(n=>n.children[0]?.textContent==='Code'),fact=facts.find(n=>n.children[0]?.textContent==='Delivery');
  assert.match(code.textContent,/oberth/);assert.doesNotMatch(code.textContent,/origin\/|released|landed/);
  assert.equal(!!fact,delivery!=='unknown');if(fact)assert.equal(fact.children[1].children[0].attrs.class,delivery==='released'?'release-version':'delivery');
 }
});

test('Activity names the working Agent while leaving authored summaries and actors intact',async()=>{
 const box=await context();
 const issue=box.workspaceIssue({id:42,activity:[{kind:'holder',summary:'Holder: worker@build',actor:'editor'},{kind:'holder',summary:'Holder: none'},{kind:'note',summary:'Holder: authored example'}]});
 assert.deepEqual(Array.from(issue.activityRows,row=>row.what),['Agent: worker@build','Agent: none','Holder: authored example']);
 assert.equal(issue.activityRows[0].agent.name,'editor');
 const events=walk(box.issueActivity(issue,new URLSearchParams())).filter(n=>n.attrs?.['data-kind']==='holder');
 assert.equal(events.length,2);
 for(const row of events){assert.doesNotMatch(row.attrs.title,/\bholder\b/i);assert.match(row.attrs.title,/Agent:/);}
});

test('detail lists every milestone membership as a separate linked fact',async()=>{
 const box=await context();box.milestoneCount=()=>"1/2";
 box.readWorkspaceIssue=async id=>box.workspaceIssue(id===42?{id:42,title:'Shared task',kind:'manual',milestones:[7,8]}:{id,title:id===7?'Release readiness':'Service reliability',kind:'milestone',milestone_summary:{counts:{open:1,closed:1}}});
 const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
 const nodes=walk(box.main),links=nodes.filter(n=>n.tag==='a'&&n.attrs.href?.startsWith('/issues?q=milestone%3A%23'));
 assert.deepEqual(links.map(n=>n.textContent),['Release readiness','Service reliability']);
});


test('unavailable memberships preserve the issue and readable sibling milestones',async()=>{
 for(const tab of ['description','activity'])for(const status of [404,503]){
  const box=await context();box.location.search='?tab='+tab;box.milestoneCount=()=>"1/2";
  box.readWorkspaceIssue=async id=>{
   if(id===42)return box.workspaceIssue({id:42,title:'Visible task',body:'Work remains readable',kind:'manual',milestones:[7,8]});
   if(id===7)throw Object.assign(new Error('Milestone unavailable'),{status});
   return box.workspaceIssue({id:8,title:'Readable plan',kind:'milestone',milestone_summary:{counts:{open:1,closed:1}}});
  };
  const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  assert.match(box.main.textContent,/Visible task/);assert.match(box.main.textContent,/Milestone #7/);assert.match(box.main.textContent,/Readable plan/);
  assert.equal(walk(box.main).filter(n=>n.tag==='a'&&n.attrs.href==='/issues?q=milestone%3A%237').length,1);
  if(tab==='description')assert.match(box.main.textContent,/Work remains readable/);
 }
});
