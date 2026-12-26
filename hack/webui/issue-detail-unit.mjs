import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=uiSource;
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(n=>n!=null),append(...nodes){this.children.push(...nodes.flat(Infinity).filter(n=>n!=null));},replaceChildren(...nodes){this.children=nodes.flat(Infinity).filter(n=>n!=null);},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}});
const walk=n=>n&&typeof n==='object'?[n,...n.children.flatMap(walk)]:[];
async function context(activityLimit){const box={h,URLSearchParams,Date,performance,main:h('main'),location:{search:''},params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null)).toString(),statusGlossary:{},tabGlossary:()=>null,time:String,fullTime:String,refName:String,visibleIssue:()=>true,document:{addEventListener(){},createDocumentFragment:()=>h('fragment')}};vm.createContext(box);const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);vm.runInContext(app.slice(app.indexOf('function countdownText('),app.indexOf('function refreshCountdowns(')),box);for(const file of ['list-filter.js','page-read.js','issue-data.js','issue-views.js','issues.js'])vm.runInContext(await source(file,{activityLimit}),box);return box;}
test('removed detail helpers have no surviving definitions or styles',async()=>{
 for(const file of ['issues.js','milestones.js'])assert.doesNotMatch(await source(file),/function (lockLine|milestoneTitle|milestoneName)\(/);
 assert.doesNotMatch(await source('issues.css'),/\.milestone-parent/);
});
test('issue rows and details use the displayed worker without inventing a lease', async () => {
 const box = await context();
 box.vendorGlyph = () => h('svg');
 const now = Date.parse('2026-12-20T10:00:00Z');
 const issue = {agent:'agy',host:'dev-box',view:'in-progress',last_worker:{owner:'old'}};
 assert.equal(box.issueListAgent(issue).textContent,'agy@dev-box');
 assert.equal(box.holder(box.workspaceIssue(issue),now).textContent,'agy@dev-box');
 issue.lock = {owner:'dev-box-agy',agent:'dev-box-agy',host:'dev-box',seconds_left:60};
 const detail = box.holder(box.workspaceIssue(issue),now);
 assert.equal(walk(detail).find(node => node.attrs.class==='holder-name').textContent,'agy@dev-box');
 assert.equal(issue.lock.agent,'dev-box-agy');
});

test('Idle rows and detail show the server work times', async () => {
 const box = await context();
 const now = Date.parse('2026-12-20T10:00:00Z');
 vm.runInContext(`Date = {parse: Date.parse, now: () => ${now}}`,box);
 box.vendorGlyph = () => h('svg');
 const columns = box.issueColumns({query:{view:'idle'}});
 const cell = name => columns.find(([label]) => label === name)[2];
 for (const [idle_since, worked_seconds, worked] of [
  ['2026-12-19T10:00:00Z', 3600, '1h'],
  ['2026-12-20T09:20:00Z', 1200, '20m']
 ]) {
  const issue = {view:'idle', idle_since, worked_seconds, last_worker:{
   agent:'builder', ended_at:'2026-12-20T10:00:00Z', expires_at:'2026-12-19T10:00:00Z'
  }};
  const detail = box.holder(box.workspaceIssue(issue),now);
  const age = walk(detail).find(node => node.attrs.class==='holder-age muted').textContent;
  assert.equal(cell('Worked')(issue).textContent, worked);
  assert.equal(age, ', '+cell('Idle for')(issue).textContent);
 }
});

test('the issue list and detail use the same label for each issue state', async () => {
 const box = await context();
 box.badge = (tone,label) => h('span',{},label);
 const listBadge = box.issueColumns({query:{view:'open'}}).find(([name])=>name==='State')[2];
 for (const [view, label] of [
  ['in-progress','In progress'], ['idle','Idle'], ['todo','Not started'], ['backlog','Backlog'], ['closed','Closed']
 ]) {
  const issue = {view, state:view==='closed'?'closed':'open'};
  assert.equal(listBadge(issue).textContent,label,view);
  assert.equal(box.workChip(box.workspaceIssue(issue).view).textContent,label,view);
 }
 for (const result of ['passed','merged','released']) assert.equal(box.workChip(result).textContent,result);
});

test('a priority write names the newest revision only while its priority and state are on the page', async () => {
 const shown = {id:42, revision:3, priority:'medium', state:'open'};
 for (const [latest, revision] of [
  [{...shown, revision:5}, 5], [{...shown, revision:5, priority:'low'}, 3], [{...shown, revision:5, state:'closed'}, 3]
 ]) {
  const box = await context(), sent = [];
  box.exchange = async (path, options) => { sent.push(JSON.parse(options.body)); };
  box.refresh = async () => {};
  const select = box.issuePriority({latestIssue:latest, controller:{signal:{aborted:false}}}, shown);
  select.value = 'high';
  select.blur = () => {};
  const change = select.attrs.onchange || select.onchange;
  await change({target:select});
  assert.deepEqual(sent, [{id:42, priority:'high', expected_revision:revision}]);
 }
});

test('milestone reasons stay beside their facts on both tabs',async()=>{
 for(const tab of ['description','activity']){
  const box=await context();box.location.search='?tab='+tab;
  box.readWorkspaceIssue=async id=>box.workspaceIssue(id===7?{id:7,title:'Example plan',kind:'milestone'}:{id:42,title:'Task',body:'Body',kind:'manual',state:'open',view:'idle',milestones:[7],milestone_summary_reason:'Milestone progress unavailable'});
  const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  const nodes=walk(box.main);
  const fact=nodes.find(n=>n.attrs.class==='row ms-row page-fact'&&n.children[0]?.textContent==='Status');
  assert.equal(fact.children[1].textContent,'Idle');
  assert.equal(nodes.filter(n=>n.attrs.class==='fact-reason'&&n.textContent==='Milestone progress unavailable').length,1);
  const milestone=nodes.find(n=>n.attrs.class==='row ms-row page-fact'&&n.children[0]?.textContent==='Milestone');assert.match(milestone.textContent,/Example plan/);
  const body=nodes.find(n=>n.attrs.class==='issue-tab-body');if(tab==='description')assert.equal(body.textContent,'Body');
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
 box.readWorkspaceIssue=async()=>box.workspaceIssue({id:42,title:'Plan',kind:'milestone',milestone_summary:{id:42,title:'Plan',counts:{views:{open:1,closed:1}}}});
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

test('Activity names the active Agent while leaving authored summaries and actors intact',async()=>{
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
 box.readWorkspaceIssue=async id=>box.workspaceIssue(id===42?{id:42,title:'Shared task',kind:'manual',milestones:[7,8]}:{id,title:id===7?'Release readiness':'Service reliability',kind:'milestone',milestone_summary:{counts:{views:{open:1,closed:1}}}});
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
   return box.workspaceIssue({id:8,title:'Readable plan',kind:'milestone',milestone_summary:{counts:{views:{open:1,closed:1}}}});
  };
  const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  assert.match(box.main.textContent,/Visible task/);assert.match(box.main.textContent,/Milestone #7/);assert.match(box.main.textContent,/Readable plan/);
  assert.equal(walk(box.main).filter(n=>n.tag==='a'&&n.attrs.href==='/issues?q=milestone%3A%237').length,1);
  if(tab==='description')assert.match(box.main.textContent,/Work remains readable/);
 }
});
