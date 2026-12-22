import {web2641Regressions} from "./web2641-regressions.mjs";
import assert from 'node:assert/strict';
import {deadline} from './cdp.mjs';

import {fixtureIssuePage, fixtureCursorPage} from './workspace-fixture.mjs';

export const designWebInjection = data =>
 '('+designWebFixture+')('+JSON.stringify(data)+','+fixtureIssuePage+','+fixtureCursorPage+')';
export function designWebFixture(data, issuePage, paginate) {
 const fetchNative = window.fetch;
 const reply = value => new Response(JSON.stringify(value), {headers:{'Content-Type':'application/json'}});
 window.designReads = [];
 window.designEvents = [];
 window.designAddLabel = label => { data.lists.issues.issues[0].labels.push(label); };
 window.designChangeTitle = title => { data.lists.issues.issues[0].short_title = title; };
 window.fetch = (path, options = {}) => {
  const {pathname, searchParams:q} = new URL(path, location.href);
  if (sessionStorage.getItem('design.refuse') && ['/api/issues','/api/repos'].includes(pathname)) {
   return Promise.resolve(new Response(JSON.stringify({reason:'Store is busy.'}),{status:403}));
  }
  if (pathname === '/api/events/wait') {
   return new Promise((resolve, reject) => {
    const signal = options.signal;
    if (signal?.aborted) { reject(signal.reason); return; }
    const emit = kind => resolve(reply({events:[{kind:kind || 'issue.updated'}], next_after_id:1}));
    window.designEvents.push(emit);
    signal?.addEventListener('abort', () => {
     window.designEvents = window.designEvents.filter(next => next !== emit);
     reject(signal.reason);
    }, {once:true});
   });
  }
  if (pathname === '/api/status') return Promise.resolve(reply(data.status));
  const kind = pathname.slice(5);
  if (!Object.hasOwn(data.lists, kind)) return fetchNative(path, options);
  window.designReads.push([kind, [...q]]);
  if (kind === 'repos') return Promise.resolve(reply({...data.catalog,
   repositories:data.catalog.repositories.filter(repo=>!repo.archived || q.get('archived')==='include')}));
  if (kind === 'issues') {
   if (!['open','in-progress','idle','backlog','closed'].includes(q.get('view'))) throw Error('Invalid issue view');
   if (q.has('repo')) {
    const selector=q.get('repo').toLowerCase();
    const matches=data.catalog.repositories.filter(({repo})=>repo.toLowerCase()===selector||repo.split('/').at(-1).toLowerCase()===selector);
    if (matches.length!==1) return Promise.resolve(new Response(JSON.stringify({reason:matches.length?'Repository name is ambiguous.':'Repository was not found.'}),
     {status:matches.length?400:404}));
    q.set('repo',matches[0].repo);
   }
   return Promise.resolve(reply({...issuePage(data.lists.issues,q,paginate,options.headers?.['Oberth-Web-Priority-Defaults'] === 'true'), agents:{count:data.online}}));
  }
  if ([...q.keys()].some(key=>!['view','since','repo','agent','ref','branch','query','upstreams','before','after','limit'].includes(key))) throw Error('Invalid run selector');
  const view=q.get('view'), repos=q.getAll('repo'), branch=(q.get('branch')||'').toLowerCase(), agent=q.get('agent'),
   words=(q.get('query')||'').toLowerCase().split(/\s+/).filter(Boolean);
  const today = view === 'failed-today' || view === 'passed-today';
  const scope=data.lists.runs.runs.filter(run=>(!q.has('upstreams') || q.get('upstreams').split(',').includes(run.repo.split('/')[0])) &&
   (today || !q.has('since') || Date.parse(run.created_at)>=Date.parse(q.get('since'))));
  const todayStart = q.get('since') || options.headers?.['Oberth-Web-Today-Start'];
  const recent = run => run.finished_at && Date.parse(run.finished_at)>=Date.parse(todayStart);
  const views={all:()=>true,running:run=>!run.held&&['queued','running'].includes(run.status),held:run=>run.held,
   'failed-today':run=>run.status==='failed'&&recent(run),'passed-today':run=>run.status==='passed'&&recent(run)};
  const filtered=scope.filter(run=>(!agent||[run.actor,run.patcher].includes(agent))&&(!q.has('ref')||run.ref===q.get('ref'))&&run.ref.toLowerCase().includes(branch)&&
   words.every(word=>[run.id,run.repo,run.ref,run.display_reason].join(' ').toLowerCase().includes(word)));
  const selected=filtered.filter(run=>!repos.length||repos.includes(run.repo));
  const counts={today:selected.filter(run=>["queued","running"].includes(run.status)||recent(run)).length,views:Object.fromEntries(Object.entries(views).map(([name, match])=>[name,selected.filter(match).length])),repositories:{}};
  for (const run of filtered.filter(views[view])) counts.repositories[run.repo]=(counts.repositories[run.repo]||0)+1;
  const page=paginate(selected.filter(views[view]),q,Number(q.get('limit'))||50);
  const suggestions={repos:[...new Set(scope.map(run=>run.repo))],agents:[...new Set(scope.flatMap(run=>[run.actor,run.patcher]).filter(Boolean))]};
  const runs=page.visible.map(({patcher,...run})=>run);
  return Promise.resolve(reply({runs, total:page.total, offset:page.offset, next_cursor:page.before,next_after:page.after,counts,suggestions}));
 };
}

export function designWebData() {
 const time = Date.parse('2026-11-16T20:22:00Z');
 const at = new Date(time - 19 * 60_000).toISOString();
 const worker = {agent:'builder', host:'worker'};
 const issues = Array.from({length:206}, (_, i) => ({
  id:601-i, title:i === 0 ? '<b>Invoice & routing</b>' : 'Invoice routing '+i, short_title:i === 0 ? '<b>Invoice & routing</b>' : '',
  body:i === 0 ? 'body keyword' : 'visible example', priority:i >= 60 && i < 66 ? 'low' : 'medium',
  labels:['ready & safe'], view:i === 0 || i === 60 ? 'in-progress' : i<=156 ? 'idle' : 'todo', repo:'origin/team/api', milestones:[8 + i % 21],
  updated_at:at, ...(i===0?{...worker,lease_expires_at:'2026-11-16T21:40:00Z',lease_seconds:7080}:i<=156?{...worker,worked_seconds:1260,idle_since:at}:{})
 }));
 Object.assign(issues[60], {lock:{agent:'builder'}, agents:{rows:[{agent:'builder',host:'worker'},{agent:'reviewer-one'},{agent:'reviewer-two'}]}});
 issues[1].milestones.push(29);
 issues[1].idle_since = new Date(time - 40 * 60_000).toISOString();
 issues[2].idle_since = new Date(time - 12 * 60_000).toISOString();
 issues[2].updated_at = new Date(time - 25 * 60_000).toISOString();
 issues.push(...[395,394].map(id=>({id,title:'Backlog sample '+id,priority:'backlog',view:'backlog',repo:'origin/team/api',updated_at:at})));
 const closedIssues = Array.from({length:51}, (_, i) => ({id:900-i,title:'Closed sample '+i,priority:'medium',view:'closed',...worker,closed_by:'releaser',
  repo:'origin/team/api',labels:['ready'],milestones:[7],closed_at:new Date(time-i*1000).toISOString()}));
 const milestones = Array.from({length:23}, (_, i) => ({id:7+i, title:'Milestone '+(i+1), parent:i > 0 ? 7 : null, upstream:'origin',
  state:i===22?'closed':'open'}));
 const runs = Array.from({length:60}, (_, i) => ({
  id:i === 0 ? '22222222' : 'run-'+i, repo:'origin/team/api', ref:'refs/heads/fix/invoice',
  status:i === 0 || i === 2 ? 'passed' : 'running',
  display_reason:i === 0 || i === 2 ? 'resumed; not evidence' : '',
  patched:i===0, patcher:i===0?'patcher':undefined,
  actor:'builder', created_at:at, started_at:at,
  finished_at:i === 0 ? '2026-11-16T20:10:00Z' : undefined
 }));
 const repositories = [
  {repo:'origin/team/api', default_branch:'refs/heads/main', recent_runs:runs.slice(0,2), display_reason:'no default branch run'},
  {repo:'mirror/team/docs', default_branch:'refs/heads/main', recent_runs:[], latest_run:runs[0]},
  {repo:'mirror/team/old', default_branch:'refs/heads/main', archived:true, recent_runs:[], latest_run:runs[0]}
 ];
 return {online:0,
  status:{version:'v0.30.0', ready:true, settings:[{name:'parallel runs', value:'8', source:'chosen'}], parts:[{name:'store', ready:true}]},
  catalog:{repositories, upstreams:[{name:'origin'}, {name:'mirror'}]},
  lists:{issues:{issues:[...issues,...closedIssues],milestones},runs:{runs},repos:{repositories}}};
}
async function eventDuringOpenRead(client) {
 const read = expression => client.evaluate(expression);
 await read(`(() => {
  const original = window.fetch;
  const completed = [];
  const row = () => document.querySelector(".issues-table a.row .ttl").textContent;
  const observer = new MutationObserver(() => completed.push(row()));
  observer.observe(document.querySelector(".issues-table"),{subtree:true,childList:true});
  window.cursorRace = {completed, observer};
  window.fetch = (path,options) => {
   const url = new URL(path,location.href);
   const result = original(path,options);
   if (url.pathname !== "/api/issues" || url.searchParams.get("view") !== "open" || cursorRace.paused) return result;
   cursorRace.paused = true;
   return new Promise(resolve => { cursorRace.release = () => resolve(result); });
  };
  designChangeTitle("First refresh title");
 })()`);
 const reached = name => deadline(name, () => read(`new Promise(resolve=>{
  const tick=()=> (${name === 'first refreshed issue page is held' ? 'cursorRace.release' : 'designEvents.length'}) ? resolve() : requestAnimationFrame(tick);
  tick();
 })`));
 const emit = () => read('designEvents.splice(0).forEach(send=>send("issue.updated"))');
 await reached('first issue wait');
 await emit();
 await reached('first refreshed issue page is held');
 await reached('second issue wait');
 await read('designChangeTitle("Current title after the second event")');
 await emit();
 await deadline('second issue event invalidates the first snapshot', () => read(`new Promise(resolve=>{
  const tick=()=>screen.dirty ? resolve() : requestAnimationFrame(tick); tick();
 })`));
 await read('cursorRace.release()');
 const paints = await deadline('the newer open snapshot paints', () => read(`new Promise(resolve=>{
  const tick=()=>{
   if (screen.reading || document.querySelector(".issues-table .ttl").textContent !== "Current title after the second event") {
    requestAnimationFrame(tick); return;
   }
   cursorRace.observer.disconnect(); resolve(cursorRace.completed);
  }; tick();
 })`));
 assert.ok(!paints.includes('First refresh title'),'an obsolete cursor snapshot painted between events');
}
async function loadingAndRetry(client) {
 const read = expression => client.evaluate(expression);
 await read(`(() => {
  const original = window.fetch;
  const params = path => new URL(path,location.href);
  window.rejectClosed = null;
  window.fetch = (path,options) => {
   const url = params(path);
   if (url.pathname !== "/api/issues" || url.searchParams.get("view") !== "closed" || window.rejectClosed) return original(path,options);
   return new Promise(resolve => {
    window.rejectClosed = () => resolve(new Response(JSON.stringify({reason:"Closed list was refused."}),{status:403}));
   });
  };
  document.querySelectorAll(".tab").item(4).click();
 })()`);
 await deadline('closed request pending', () => read(`new Promise(resolve=>{
  const tick=()=>window.rejectClosed ? resolve() : requestAnimationFrame(tick); tick();
 })`));
 assert.equal(await read('document.querySelector(".list-card").getAttribute("aria-busy")'),'true');
 assert.equal(await read('getComputedStyle(document.querySelector(".list-card .scroll")).transitionDelay'),'0.3s','a quick read dims the table');
 await deadline('a slow read dims the table', () => read(`new Promise(resolve=>{
  const tick=()=>getComputedStyle(document.querySelector(".list-card .scroll")).opacity==="0.46" ? resolve() : requestAnimationFrame(tick); tick();
 })`));
 await read('window.rejectClosed(); screen.reading');
 assert.equal(await read('document.querySelector(".list-feedback p").textContent'),'Closed list was refused.');
 assert.equal(await read('document.querySelector(".list-card .scroll").hidden'),true);
 assert.equal(await read('document.querySelector(".issues-rail").hidden'),true,'Closed failure must clear the previous tab’s milestone rail');
 await read('document.querySelector(".list-feedback button").click(); screen.reading');
 assert.equal(await read('document.querySelector(".list-card .scroll").hidden'),false);
 assert.equal(await read('document.querySelector(".issues-table .ttl").textContent'),'Closed sample 0');
}
async function closedRepositoryAndPriority(client) {
 const read = expression => client.evaluate(expression);
 const load = async (path, selector = '.list-table .thead') => {
  await client.loaded(path, selector);
  await read('screen.reading');
 };
 await load('/issues?q=is%3Aclosed+pri%3Anone');
 assert.equal(await read('document.querySelectorAll(".issues-table a.row").length'),0,'Closed with no priorities must zero its milestone counts');
 assert.ok(await read('[...document.querySelectorAll(".issues-rail .msr > :last-child")].every(cell => cell.textContent === "0")'),
  'Closed with no priorities must zero its milestone counts');

 await load('/issues?q=is%3Aclosed+repo%3AAPI','.list-feedback p');
 assert.equal(await read('document.querySelector(".list-feedback p").textContent'),'Repository name is ambiguous.');
 assert.equal(await read('designReads.filter(([kind])=>kind==="issues").length'),1);
 await load('/issues?q=is%3Aclosed+repo%3Aorigin%2Fteam%2Fapi');
 assert.equal(await read('document.querySelector(".issues-table a.row").dataset.key'),'900');
 await read('document.querySelector(".issues-table [data-key=before]").click(); screen.reading');
 assert.equal(await read('document.querySelector(".issues-table .foot .num").textContent'), '51–51 of 51');
 await read('document.querySelector(".issues-table [data-key=after]").click(); screen.reading');
 assert.equal(await read('document.querySelector(".issues-table .foot .num").textContent'), '1–50 of 51');

 for (const [path, noun, view] of [['issues','issues','open'], ['issues','issues','closed'], ['runs','runs','all']]) {
  await load('/' + path + '?q=is%3A' + view, '.list-table .row');
  for (const repo of ['', 'origin/team/', 'DoesNotExist']) {
   await read(`{ const input = document.querySelector('#q'); input.value = ${JSON.stringify('is:' + view + ' repo:' + repo)};
    input.dispatchEvent(new Event('input')); }`);
   await deadline('unknown repository displays an empty list', () => read(`new Promise(resolve => {
    const done = () => !screen.filterPending && !screen.reading ? resolve() : requestAnimationFrame(done); done();
   })`));
   assert.deepEqual(await read(`({
    empty: document.querySelector('.list-table .empty')?.textContent,
    rows: document.querySelectorAll('.list-table .row').length,
    error: !document.querySelector('.list-feedback').hidden || !!document.querySelector('#notice button')
   })`), {empty: 'No ' + noun + ' match repo:' + repo + '.', rows: 0, error: false},
   'unknown repository must be an ordinary empty list');
  }
 }
}

async function tabCountsMatchLists(client) {
 const read = expression => client.evaluate(expression);
 for (const priority of ['', ' pri:low']) {
  await client.loaded('/issues?q='+encodeURIComponent('label:tab-check'+priority),'.list-table .thead');
  await read('screen.reading');
  const counts = await read('[...document.querySelectorAll(".tab .cnt")].map(node=>Number(node.textContent))');
  for (let i=0; i<counts.length; i++) {
   await read(`document.querySelectorAll(".tab")[${i}].click(); screen.reading`);
   assert.equal(await read('document.querySelectorAll(".issues-table a.row").length'),counts[i],
    'tab '+i+' shows the same count from the landing page'+priority);
  }
 }
}

async function runTabCountsMatchLists(client) {
 const read = expression => client.evaluate(expression);
 for (const filter of ['', ' repo:api', ' agent:builder branch:invoice']) {
  await client.loaded('/runs?q='+encodeURIComponent('is:all'+filter),'.list-table .thead');
  await read('screen.reading');
  const counts = await read('[...document.querySelectorAll(".tab .cnt")].map(node=>Number(node.textContent))');
  assert.deepEqual(counts,[60,58,0,0,1],'run history includes today counts without narrowing history');
  for (let i=0; i<counts.length; i++) {
   await read(`document.querySelectorAll(".tab")[${i}].click(); screen.reading`);
   const total = await read('Number(document.querySelector(".list-table .foot .num").textContent.split(" of ").at(-1))');
   assert.equal(total,counts[i],'run tab '+i+' count agrees with its list'+filter);
  }
 }
}

async function backlogPriority(client) {
 const read = expression => client.evaluate(expression);
 const path = '/issues?q=is:backlog+pri:none';
 await client.loaded('/issues/72','select[aria-label=Priority]');
 const change = async priority => {
  await read(`(() => {
   const select = document.querySelector('select[aria-label=Priority]');
   select.focus();
   select.value = ${JSON.stringify(priority)};
   select.dispatchEvent(new Event('change'));
  })()`);
  await deadline('priority persisted',()=>read(`new Promise(resolve=>{
   const tick=()=>document.querySelector('select[aria-label=Priority]')?.value===${JSON.stringify(priority)}&&
    !document.querySelector('select[aria-label=Priority]').disabled ? resolve() : requestAnimationFrame(tick);
   tick();
  })`));
 };
 await change('backlog');
 await read('screen.reading');
 assert.equal(await read(`document.activeElement.getAttribute('aria-label')`),'Priority','a saved priority keeps the keyboard focus');
 await client.loaded(path,'.issues-table a.row');
 assert.equal(await read('document.querySelector(".tab[aria-current=page]").textContent'),'Backlog2','setting backlog updates the facet');
 assert.ok(await read(`document.querySelector('.issues-table [data-key="72"]') !== null`),'the updated issue appears in Backlog');
 await client.loaded('/issues/72','select[aria-label=Priority]');
 // Another writer saves first: the refusal must leave a page that can save next.
 await read(`exchange('/api/issues/update',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:72,priority:'low'})}).then(()=>{})`);
 await read(`(() => {
  const select = document.querySelector('select[aria-label=Priority]');
  select.value = 'high'; select.dispatchEvent(new Event('change'));
 })()`);
 await deadline('refused priority reads the issue again',()=>read(`new Promise(resolve=>{
  const tick=()=>document.querySelector('select[aria-label=Priority]').value==='low'?resolve():requestAnimationFrame(tick);
  tick();
 })`));
 assert.notEqual(await read(`document.querySelector('#notice').textContent`),'','a refused priority keeps its reason on the page');
 await change('medium');
 await client.loaded(path,'.issues-table a.row');
 assert.equal(await read('document.querySelector(".tab[aria-current=page]").textContent'),'Backlog1','clearing backlog updates the facet');
 assert.ok(await read(`document.querySelector('.issues-table [data-key="72"]') === null`),'the updated issue leaves Backlog');
}

async function emptyUpstream(client) {
 const read = expression => client.evaluate(expression);
 await read('localStorage.setItem("oberth.upstreams","[]")');
 for (const [path,kind] of [['/issues?q=is:open+upstream:*','issues'],['/runs?q=is:all+upstream:*','runs'],['/repos?q=is:all+upstream:*','repos'],['/status','status']]) {
  const selector = kind==='status'?'.server-facts .page-fact':'.list-table .empty';
  await client.loaded(path,selector);
  if (kind==='status') {
   assert.equal(await read(`document.querySelectorAll('.server-facts [data-key]').length`),0);
   assert.deepEqual(await read(`designReads.filter(([key])=>['runs','issues'].includes(key))`),[]);
  } else {
   assert.equal(await read('document.querySelectorAll(".list-table a.row").length'),0,kind+' None must hide all rows');
   if (kind!=='repos') {
    const used = await read(`designReads.filter(([key])=>key===${JSON.stringify(kind)})
     .map(([,args])=>args.find(([key])=>key==="upstreams")?.[1])`);
    assert.deepEqual(used,[''],kind+' None must send an empty upstream selector');
   }
  }
 }
 await read('localStorage.removeItem("oberth.upstreams")');
}
export async function designWeb(client) {
 await web2641Regressions(client, designWebData, designWebInjection);
 await backlogPriority(client);
 const filters = designWebData();
 const mirror = {repo:'mirror/team/api'};
 filters.catalog.repositories.push(mirror);
 const closed = filters.lists.issues.issues.find(row => row.view === 'closed');
 filters.lists.issues.issues.unshift({...closed, id:901, ...mirror}, {...closed, view:'in-progress', id:902, ...mirror});
 filters.lists.issues.milestones.unshift({id:72,title:'Mirror-only milestone',state:'open',...mirror});
 const tabRows = filters.lists.issues.issues;
 for (const row of [tabRows.find(row=>row.priority==='low' && row.view==='in-progress'),
  tabRows.find(row=>row.priority==='low' && row.view==='idle'), tabRows.find(row=>row.view==='backlog'), closed]) {
  row.labels = [...(row.labels || []), 'tab-check'];
 }
 tabRows.find(row=>row.id===901).priority = 'low';
 tabRows.find(row=>row.id===901).labels = ['tab-check'];

 const focused = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:designWebInjection(filters)});
 try {
  await closedRepositoryAndPriority(client);
  await tabCountsMatchLists(client);
  await runTabCountsMatchLists(client);
 }
 finally { await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:focused.identifier}); }
 const fixture = designWebData();
 fixture.status.detail = 'Store diagnostic';
 fixture.lists.issues.issues[0].repo = 'origin/team/warehouse-export';
 fixture.lists.runs.runs[1].display_reason = 'Package the warehouse export and verify that the generated manifest matches the inventory.';
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:designWebInjection(fixture)});
 const read = expression => client.evaluate(expression);
 const settled = () => read('screen.reading');
 const action = async expression => { await read(expression); await settled(); };
 const expect = (expression, expected) => read(expression).then(actual => assert.deepEqual(actual, expected));
 const live = () => deadline('live event paints the list', () => read(`new Promise(resolve => {
  const count=designReads.length;
  const tick=()=>{
   if (designReads.length > count && !screen.reading) return resolve();
   if (designReads.length === count && designEvents.length) designEvents.splice(0).forEach(send=>send());
   requestAnimationFrame(tick);
  };
  tick();
 })`));
 const discover = () => deadline('settled upstream choices', () => read(`new Promise(resolve => {
  const done=()=>{if(!document.querySelector('#upstream-options input'))return; observer.disconnect();resolve();};
  const observer=new MutationObserver(done);observer.observe(document.body,{subtree:true,childList:true});done();
 })`));
 try {
  await client.loaded('/issues','.issues-table a.row');
  await settled();
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Open200');
  await expect('document.querySelector(".combo b").textContent','High, Medium');
  await expect('document.querySelector(".combo .small").textContent','· 6 low hidden');
  await expect('document.querySelector(".tab:last-child").textContent','Closed51');
  await expect('document.querySelector(".list-pages .num").textContent','1–50 of 200');
  await expect('designReads.filter(([kind])=>kind==="issues").length',1);
  await expect('document.querySelector(".issues-rail .msr .num.b").textContent','200');
  await expect('document.querySelector(".issues-rail .foot > span").textContent','Click to filter · again to clear');
  await expect('document.querySelector(".issues-rail [data-key=none]") === null',true);
  await expect(`(() => {const target=document.querySelector(".list-card .scroll");target.focus();return target.dispatchEvent(new KeyboardEvent("keydown",{key:"ArrowRight",bubbles:true,cancelable:true}));})()`,true);
  await expect('document.querySelector(".list-pages .num").textContent','1–50 of 200');
  await expect('document.querySelector(".ttl").textContent','<b>Invoice & routing</b>');
  await expect('document.querySelector(".ttl b") === null && document.querySelector(".list-table").style.getPropertyValue("--columns").length > 0',true);
  await expect('document.querySelector(".list-table .row").getBoundingClientRect().height',37);
  await expect('document.querySelector(".list-card").getBoundingClientRect().top === document.querySelector(".list-rail").getBoundingClientRect().top',true);
  await action('document.querySelector(".list-pages button:last-child").click()');
  await expect('document.querySelector(".list-pages .num").textContent','51–100 of 200');
  await expect('designReads.filter(([kind])=>kind==="issues").length',2);
  await action('document.querySelector(".list-pages button").click()');
  await expect('document.querySelector(".list-pages .num").textContent','1–50 of 200');
  await action('document.querySelector(".issues-rail .list-pages button:last-child").click()');
  await expect('document.querySelector(".issues-rail .list-pages .num").textContent','21–22 of 22');
  await action('document.querySelector(".issues-rail .list-pages button").click()');
  await action('document.querySelector(".msr").click()');
  await expect('new URL(location.href).searchParams.get("q")?.trim()','is:open milestone:#7');
  await action('document.querySelector(".msr").click()');
  await action('document.querySelector(".tab[title^=Started]").click()');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Idle150');
  await expect('document.querySelector(".issues-table .foot > span").textContent','Sorted by priority, then most recently left');
  await expect('document.querySelector(".issues-table a.row").dataset.key','599');
  await action('document.querySelector(".tab").click()');
  await action('document.querySelector(".tab:nth-child(2)").click()');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','In progress2');
  await expect('document.querySelectorAll(".issues-table a.row").length',2);
  await expect('document.querySelector(".combo b").textContent','Any');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:in-progress');
  await expect('document.querySelector(".issue-agents").textContent','builder@worker +2');
  await expect('document.querySelector(".issue-agents").title','builder@worker, reviewer-one, reviewer-two');
  await client.loaded('/issues?q=is:in-progress','.issue-agents');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','In progress2');
  await action('document.querySelector(".tab").click()');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:open');
  await expect('document.querySelector(".combo b").textContent','High, Medium');
  await read('document.querySelector(".combo").click(); document.querySelector("#priority-options input:last-of-type").focus()');
  await read('scrollTo(0,340)');
  const menu = await read('({y:scrollY,key:document.activeElement.getAttribute("aria-label")})');
  const readsBeforeEvent = await read('designReads.length');
  await live();
  await expect('designReads.length',readsBeforeEvent + 1);
  await expect('({y:scrollY,key:document.activeElement.getAttribute("aria-label"),open:!document.querySelector("#priority-options").hidden})',{...menu,open:true});
  await eventDuringOpenRead(client);
  await read('document.activeElement.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true}))');
  await expect('document.activeElement.matches(".combo")',true);
  await read('document.body.dispatchEvent(new KeyboardEvent("keydown",{key:"/",bubbles:true}))');
  await expect('document.activeElement.id === "q" && !document.querySelector(".sugg").hidden',true);
  await read('document.querySelector(".sugg .sv").focus(); designAddLabel("new-label")');
  await live();
  assert.equal(await read('!document.querySelector(".sugg").hidden && document.activeElement.dataset.key === "is:in-progress"'),
   true, 'a new label preserves the focused suggestion and menu');
  await expect(`!!document.querySelector('.sv[data-key="label:new-label"]')`,true);
  await read('document.querySelector("#q").focus()');
  await action('document.querySelector(".sv[data-key^=label]").click()');
  await expect('new URL(location.href).searchParams.get("q").includes(\'label:"ready & safe"\')',true);
  await read('const q=document.querySelector("#q"); q.value="is:open pri:high,medium body keyword"; q.setSelectionRange(25,27); q.dispatchEvent(new Event("input",{bubbles:true}));');
  await read('refresh(screen)');
  await deadline('read typed query', () => read(`new Promise(resolve => {
   const found=()=>!screen.filterPending && screen.reading===null;
   const tick=()=>found()?resolve():requestAnimationFrame(tick); tick();
  })`));
  await expect('({value:q.value,start:q.selectionStart,end:q.selectionEnd,focus:document.activeElement===q})',
   {value:'is:open pri:high,medium body keyword',start:25,end:27,focus:true});
  await expect('Array.from(new URL(location.href).searchParams.keys())',['q']);
  await expect('designReads.some(([kind,args])=>kind==="issues" && args.some(([key,value])=>key==="query"&&value==="body keyword"))',true);
  await expect('document.querySelectorAll(".issues-table a.row").length',1);
  await client.loaded('/issues?q=is:open+pri:none+milestones:closed','.list-card .empty');
  await expect('designReads.some(([kind,args])=>kind==="issues" && args.some(([key,value])=>key==="milestone_state"&&value==="closed"))',true);
  await expect('designReads.some(([kind,args])=>kind==="issues" && args.some(([key,value])=>key==="priority" && value==="none"))',true);
  await expect('document.querySelectorAll(".issues-table a.row").length',0);
  await expect(`document.querySelector('.issues-rail [data-key="29"]')`,null);
  await expect('document.querySelector(".issues-rail .foot > span").textContent','Click to filter · again to clear · 1 milestone left out');
  await client.loaded('/issues?q=is:open+milestones:closed','.issues-rail [data-key="29"]');
  await expect(`document.querySelector('.issues-rail [data-key="29"] .num:last-child').textContent`,'1');
  await read('sessionStorage.setItem("design.refuse","1")');
  await client.loaded('/issues','.list-feedback p');
  await deadline('both first reads were refused', () => read(`new Promise(resolve=>{
   const tick=()=>!screen.reading && document.querySelector(".list-feedback p") ? setTimeout(resolve) : requestAnimationFrame(tick); tick();
  })`));
  await expect('document.querySelector("#notice").textContent','');
  await read('sessionStorage.removeItem("design.refuse")');
  await action('document.querySelector(".list-feedback button").click()');
  await expect('document.querySelector("#notice").textContent','');
  await expect('document.querySelector(".issues-table .ttl") !== null',true);
  await client.loaded('/issues?q=is:backlog+pri:high','.issues-table a.row');
  await expect('document.querySelector(".combo .small").hidden',true);
  await client.loaded('/issues?q=is:backlog+pri:none','.issues-table a.row');
  await expect('document.querySelectorAll(".issues-table a.row").length',2);
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Backlog2');
  await expect('document.querySelector(".combo b").textContent','None');
  await client.loaded('/issues?q=is:closed+pri:medium+agent:builder+label:ready+repo:api+milestone:%237','.issues-table a.row');
  await expect('document.querySelector(".issues-table .thead").textContent.includes("Closed by")',true);
  await read('document.querySelector(".combo").click()');
  assert.deepEqual(await read('Array.from(document.querySelectorAll("#priority-options .popt .num"),cell=>[cell.textContent,cell.hidden])'),
   [['0',false],['51',false],['0',false]], 'Closed displays the server priority counts');
  await read('document.querySelector(".combo").click()');
  await expect('document.querySelector(".issues-table .foot > span").textContent','Sorted by closed time, newest first');
  await expect('document.querySelector(".issues-table a.row").textContent.includes("releaser")',true);
  await expect('document.querySelector(".combo .small").hidden',true);
  await expect('document.querySelector(".ttl").textContent','Closed sample 0');
  await action('document.querySelector(".list-card .list-pages button:last-child").click()');
  await expect('document.querySelector(".ttl").textContent','Closed sample 50');
  await expect('designReads.filter(([kind,args])=>kind==="issues"&&args.some(([key,value])=>key==="view"&&value==="closed")).every(([,args])=>args.some(([key,value])=>key==="agent"&&value==="builder"))',true);
  await client.loaded('/issues','.issues-table a.row');
  await loadingAndRetry(client);
  await client.loaded('/runs?q=is:all','.runs-table a.row');
  await expect('document.querySelector(".badge").title','Patched and resumed: passed, but not evidence');
  await expect('document.querySelectorAll(".runs-table .row .badge")[2].title','Resumed: passed, but not evidence');
  await expect('document.querySelectorAll(".runs-table .row")[2].lastChild.textContent','resumed, passed · not evidence');
  await action('document.querySelector(".list-pages button:last-child").click()');
  await expect('document.querySelector(".list-pages .num").textContent','51–60 of 60');
  await expect('designReads.filter(([kind])=>kind==="runs").at(-1)[1].find(([key])=>key==="before")?.[1]','run-49');
  await action('document.querySelector(".list-pages button").click()');
  await action('document.querySelector(".runs-rail .msr").click()');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:all repo:origin/team/api');
  await expect('new URL(document.querySelector(".runs-table a.row").href).pathname','/runs/22222222');
  await action('document.querySelector(".tab[title^=Failed]").click()');
  await expect('designReads.filter(([kind])=>kind==="runs").at(-1)[1].some(([key,value])=>key==="view"&&value==="failed-today")',true);
  await client.loaded('/runs?q=branch:fix%2Finvoice','.runs-table a.row');
  await expect('designReads.filter(([kind])=>kind==="runs").at(-1)[1].find(([key])=>key==="branch")?.[1]','fix/invoice');
  await read('document.querySelector("#q").focus()');
  await expect('Array.from(document.querySelectorAll(".sugg .sk"),node=>node.textContent).includes("agent:")',true);
  await action(`document.querySelector('.sv[data-key="agent:patcher"]').click()`);
  await expect('document.querySelectorAll(".runs-table .row").length',1);
  await client.loaded('/runs?q=branch:fix%2Finvoice','.runs-table a.row');
  await client.loaded('/repos','.repos-table a.row');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','All2');
  await action('document.querySelector(".combo input").click()');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:all archived:yes');
  await discover();
  await read('document.querySelector("#upstream-toggle").click()');
  await action('document.querySelector("#upstream-options input").click()');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:all archived:yes');
  await expect('!document.querySelector("#upstream-options").hidden',true);
  await read('document.querySelector("#upstream-options .hrow button").click()');
  await client.loaded('/repos?q=is:healthy+upstream:mirror','.repos-table a.row');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Healthy1');
  await expect('document.title','oberth · repositories');
  await action(`document.querySelector('header nav a[href^="/runs"]').click()`);
  await expect('new URL(location.href).searchParams.get("q")','branch:fix/invoice');
  await expect('document.title','oberth · runs');
  await action(`document.querySelector('header nav a[href^="/repos"]').click()`);
  await expect('new URL(location.href).searchParams.get("q")','is:healthy upstream:mirror');
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs','.runs-table a.row');
  await expect(`(() => {
   const scroller = document.querySelector('.list-card .scroll');
   const message = [...document.querySelectorAll('.runs-table .row .cell:last-child > .ell')].find(cell => cell.textContent.startsWith('Package the warehouse export'));
   return scroller.scrollWidth === scroller.clientWidth && message?.scrollWidth > message?.clientWidth && getComputedStyle(message).textOverflow === 'ellipsis';
  })()`, true);
  for (const [width,height] of [[1480,900],[1280,900],[390,844]]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
   for (const path of width === 1280 ? ['/issues','/issues?q=is:in-progress'] : ['/issues','/runs','/repos','/status']) for (const palette of ['light','dark']) {
    await client.loaded(path,path === '/status' ? '.cfgrow' : '.list-table a.row');
    await read(`theme("${palette}")`);
    await expect('document.documentElement.scrollWidth <= innerWidth',true);
    if (path.startsWith('/issues')) {
     const metrics = await read(`(() => {
     const rows = [...document.querySelectorAll('.issues-table .row')];
     const repo = rows[0].children[2].firstElementChild, start = repo.firstElementChild, text = document.createRange();
     text.setStart(start.firstChild,0);text.setEnd(start.firstChild,4);
     return {name:start.textContent, full:repo.title, suffix:JSON.parse(getComputedStyle(repo.lastElementChild,'::after').content),
      prefixFits:text.getBoundingClientRect().width < start.clientWidth, clipped:start.scrollWidth > start.clientWidth,
      ellipsis:getComputedStyle(start).textOverflow, repoWidth:repo.clientWidth, issueWidth:rows[0].children[1].clientWidth,
      oneLine:rows.every(row => row.getBoundingClientRect().height === 37)};
     })()`);
     assert.equal(metrics.name, 'warehouse-export');
     assert.equal(metrics.full, 'origin/team/warehouse-export');
     assert.ok(metrics.oneLine && metrics.issueWidth >= 150 &&
      (width === 1480 ? metrics.repoWidth >= 125 && !metrics.clipped && !metrics.suffix :
       metrics.repoWidth <= 68 && metrics.clipped && metrics.prefixFits && metrics.suffix === 'port' && metrics.ellipsis === 'ellipsis'),
      JSON.stringify({width,metrics}));
    }
    if (width === 390 && path !== '/status') {
     await expect('getComputedStyle(document.querySelector(".list-card .scroll")).overflowX','auto');
     await expect('document.querySelector(".list-card .scroll").scrollWidth > document.querySelector(".list-card .scroll").clientWidth',true);
    }
    if (width === 390 && ['/issues','/runs'].includes(path)) await expect('document.querySelector(".list-rail").getBoundingClientRect().top > document.querySelector(".list-card").getBoundingClientRect().bottom',true);
   }
  }
  await client.loaded('/status','.server-facts summary');
  await settled();
  await read('const summary=document.querySelector(".server-facts summary");summary.parentElement.open=true;summary.focus()');
  await live();
  assert.equal(await read('document.activeElement.matches(".server-facts details[open] summary")'),true,
   'Status keeps focus on the open Detail summary during a live refresh');
  await emptyUpstream(client);
  return {views:4, viewports:3, themes:2};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
