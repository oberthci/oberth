import assert from 'node:assert/strict';
import {deadline} from './cdp.mjs';

export function designWebFixture(data) {
 const fetchNative = window.fetch;
 const reply = value => new Response(JSON.stringify(value), {headers:{'Content-Type':'application/json'}});
 const page = (rows, q, key, size) => {
  if (data.strictRepos && key === 'issues') {
   const before = Number(q.get('before')), after = Number(q.get('after'));
   const matching = rows.filter(row => before ? row.id < before : !after || row.id > after);
   const visible = after ? matching.slice(-size) : matching.slice(0,size);
   const offset = rows.filter(row => row.id > (visible[0]?.id ?? (before ? before - 1 : after))).length;
   return {[key]:visible, offset, total:rows.length, before:offset+visible.length<rows.length ? visible.at(-1)?.id : undefined,
    after:offset ? visible[0]?.id : undefined};
  }
  const position = direction => rows.findIndex(row => String(row.id) === q.get(direction));
  const offset = q.has('before') ? position('before') + 1 : q.has('after') ? Math.max(0,position('after') - size) : 0;
  const visible = rows.slice(offset,offset+size), older = offset+size < rows.length;
  return {[key]:visible, offset, total:rows.length, before:older ? visible.at(-1)?.id : undefined, after:offset ? visible[0]?.id : undefined};
 };
 window.designReads = [];
 window.designEvents = [];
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
  if (pathname === '/api/runs/counts') {
   window.designReads.push(['counts', [...q]]);
   return Promise.resolve(reply(q.has('by_repo') ? (q.has('since') ? data.runDay : data.runCounts) : data.today));
  }
  if (pathname === '/api/repos' && q.has('names_only')) return Promise.resolve(reply(data.catalog));
  if (pathname === '/api/issues' && !q.has('view')) return Promise.resolve(reply({agents:{count:data.online}}));
  const kind = pathname.slice(5);
  if (!Object.hasOwn(data.lists, kind)) return fetchNative(path, options);
  window.designReads.push([kind, [...q]]);
  if (data.strictRepos && ['issues','runs'].includes(kind)) {
   for (const selector of [...q.getAll('repos'), ...q.getAll('repo')]) {
    const matches = data.catalog.repositories.filter(({repo}) => repo === selector || repo.split('/').at(-1) === selector);
    if (matches.length !== 1) return Promise.resolve(new Response(JSON.stringify({reason:matches.length ? 'Repository name is ambiguous.' : 'state record was not found'}),
     {status:matches.length ? 400 : 404}));
   }
  }
  const sample = data.lists[kind], view = q.get('view'), words = (q.get('query') || '').toLowerCase();
  const size = Number(q.get('limit')) || 50;
  if (kind === 'repos') return Promise.resolve(reply({repositories:sample.repositories.filter(repo => !repo.archived || q.get('archived') === 'include')}));
  const scope = row => !q.has('upstreams') || !row.repo || q.get('upstreams').split(',').includes(row.repo.split('/')[0]);
  if (kind === 'runs') {
   const repos = q.getAll('repos'), ref = q.get('ref_glob')?.replace(/^\*|\*$/g,'');
   const rows = sample.runs.filter(run => scope(run) && (!words || [run.id,run.repo,run.ref,run.message].join(' ').toLowerCase().includes(words)) &&
    (!repos.length || repos.includes(run.repo) || repos.includes(run.repo.split('/').at(-1))) &&
    (!ref || run.ref.includes(ref)) && (!q.has('status') || run.status === q.get('status')) &&
    (view === 'held' ? run.held : view !== 'running' || run.status === 'running' && !run.held));
   const out = page(rows,q,'runs',size);
   return Promise.resolve(reply({runs:out.runs,total:view==='all'&&!q.has('status')&&!words?sample.total??out.total:out.total,
    offset:out.offset,next_cursor:out.before,next_after:out.after}));
  }
  if (!['all','closed'].includes(view) || q.has('agent')) throw Error('Request uses a future issue field');
  const closed = view === 'closed', selected = q.getAll('milestones').map(Number);
  const parents = new Map(sample.milestones.map(item=>[item.id,item.milestones?.[0]]));
  const rows = (q.get('kind') === 'milestone' ? sample.milestones : sample.issues.filter(row => (row.view === 'closed') === closed)).filter(row => {
   const membership = row.milestones?.length ? row.milestones.flatMap(id=>[id,parents.get(id)]) : [0];
   return scope(row) && (!words || [row.id,row.title,row.body,row.repo,...(row.labels||[])].join(' ').toLowerCase().includes(words)) &&
    (!q.has('priority') || q.get('priority').split(',').includes(row.priority)) && (!q.has('repo') || row.repo?.endsWith(q.get('repo'))) &&
    (!q.has('label') || row.labels?.includes(q.get('label'))) && (!selected.length || selected.some(id=>membership.includes(id)));
  });
  const out = page(rows,q,'issues',size);
  const counts = {closed:sample.closedTotal??sample.issues.filter(row=>row.view==='closed').length,
   high:rows.filter(row=>row.priority==='high').length,medium:rows.filter(row=>row.priority==='medium').length,low:rows.filter(row=>row.priority==='low').length};
  const milestones = sample.milestones.filter(item => item.state === (q.get('milestone_state') || 'open') &&
   (!data.strictRepos || !q.has('repo') || !item.repo || item.repo === q.get('repo')));
  const panelArgs = new URLSearchParams();
  for (const key of ['before','after']) if (q.has('milestone_'+key)) panelArgs.set(key,q.get('milestone_'+key));
  const workspace = q.has('workspace') ? page(milestones,panelArgs,'milestones',Number(q.get('milestone_limit'))) : undefined;
  const total = closed && size === 1 && !words && !q.has('label') && !q.has('repo') && !selected.length ? counts.closed : out.total;
  return Promise.resolve(reply({issues:out.issues.map(row=>({...row,body:''})), counts, workspace, total,
   offset:out.offset,next_before:out.before,next_after:out.after}));
 };
}

export function designWebData() {
 const time = Date.parse('2026-11-16T20:22:00Z');
 const at = new Date(time - 19 * 60_000).toISOString();
 const worker = {agent:'builder', host:'worker', acquired_at:'2026-11-16T19:42:00Z', expires_at:'2026-11-16T21:40:00Z'};
 const views = ['working','review','blocked','merged','idle','backlog'];
 const issues = Array.from({length:206}, (_, i) => ({
  id:601-i, title:i === 0 ? '<b>Invoice & routing</b>' : 'Invoice routing '+i, short_title:i === 0 ? '<b>Invoice & routing</b>' : '',
  body:i === 0 ? 'body keyword' : 'visible example', priority:i >= 60 && i < 66 ? 'low' : 'medium',
  labels:['ready & safe'], view:i === 0 ? views[0] : views[1+(i-1)%5], repo:'origin/team/api', milestones:[28],
  updated_at:at, ...(i === 0 ? {lock:worker} : {last_worker:{...worker,ended_at:at}})
 }));
 const closedIssues = Array.from({length:51}, (_, i) => ({id:900-i,title:'Closed sample '+i,priority:'medium',view:'closed',last_worker:{...worker,ended_at:at},
  repo:'origin/team/api',labels:['ready'],milestones:[7],closed_at:new Date(time+i*1000).toISOString()}));
 const milestones = Array.from({length:23}, (_, i) => ({id:7+i, title:'Milestone '+(i+1), milestones:i > 0 ? [7] : [],
  state:i===22?'closed':'open', counts:{closed:2,open:8}}));
 const runs = Array.from({length:60}, (_, i) => ({
  id:i === 0 ? '22222222' : 'run-'+i, repo:'origin/team/api', ref:'refs/heads/fix/invoice',
  status:i === 0 || i === 2 ? 'passed' : 'running',
  display_reason:i === 0 || i === 2 ? 'resumed; not evidence' : '',
  assist_detail:i === 0 ? 'patched and resumed, passed' : i === 2 ? 'resumed without a patch, passed' : '',
  actor:'builder', created_at:at, started_at:at,
  finished_at:i === 0 ? '2026-11-16T20:10:00Z' : undefined, message:'Invoice routing'
 }));
 const repositories = [
  {repo:'origin/team/api', default_branch:'refs/heads/main', recent_runs:runs.slice(0,2), display_reason:'no default branch run'},
  {repo:'mirror/team/docs', default_branch:'refs/heads/main', recent_runs:[], latest_run:runs[0]},
  {repo:'mirror/team/old', default_branch:'refs/heads/main', archived:true, recent_runs:[], latest_run:runs[0]}
 ];
 return {online:0, today:{queued:0, running:3, failed:2, passed:10, cancelled:0},
  status:{version:'v0.30.0', ready:true, settings:[{name:'parallel runs', value:'8', source:'chosen'}], parts:[{name:'store', ready:true}]},
  catalog:{repositories, upstreams:[{name:'origin'}, {name:'mirror'}]},
  runCounts:{repositories:[{repo:'origin/team/api',counts:{passed:545,failed:2,running:59}},{repo:'mirror/team/docs',counts:{passed:1}}],views:{held:[]}},
  runDay:{repositories:[{repo:'origin/team/api',counts:{passed:10,failed:2,running:1}}]},
  lists:{issues:{issues:[...issues,...closedIssues],milestones},runs:{runs,total:607},repos:{repositories}}};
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
   if (url.pathname !== "/api/issues" || url.searchParams.get("before") !== "502" || cursorRace.paused) return result;
   cursorRace.paused = true;
   return new Promise(resolve => { cursorRace.release = () => resolve(result); });
  };
  designChangeTitle("First refresh title");
 })()`);
 const reached = name => deadline(name, () => read(`new Promise(resolve=>{
  const tick=()=> (${name === 'third issue page is held' ? 'cursorRace.release' : 'designEvents.length'}) ? resolve() : requestAnimationFrame(tick);
  tick();
 })`));
 const emit = () => read('designEvents.splice(0).forEach(send=>send("issue.updated"))');
 await reached('first issue wait');
 await emit();
 await reached('third issue page is held');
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
 assert.equal(await read('document.querySelectorAll(".issues-table a.row").length'),0);
 assert.ok(await read('[...document.querySelectorAll(".issues-rail .msr > :last-child")].every(cell => cell.textContent === "0")'),
  'Closed with no priorities must zero its milestone counts');

 await load('/issues?q=is%3Aopen+repo%3Aapi', '.issues-table a.row');
 assert.ok(await read('document.querySelectorAll(".issues-table a.row").length') > 1, 'short repository matches Open across upstreams');
 await load('/issues?q=is%3Aclosed+repo%3AAPI');
 assert.deepEqual(await read('[...document.querySelectorAll(".issues-table a.row")].slice(0,2).map(row => row.dataset.key)'), ['901','900'],
  'short Closed repository must include both upstreams in page order');
 assert.equal(await read(`document.querySelector('.issues-rail [data-key="28"] .b')?.textContent`),'4','Closed rail sums a milestone shared by both upstreams');
 await read('document.querySelector(".issues-rail [data-key=milestone_before]").click(); screen.reading');
 assert.equal(await read(`document.querySelector('.issues-rail [data-key="72"] .b')?.textContent`),'3','Closed rail pages to a milestone exclusive to the second upstream');
 await read('document.querySelector(".issues-rail [data-key=milestone_after]").click(); screen.reading');
 await read('document.querySelector(".issues-table [data-key=before]").click(); screen.reading');
 assert.equal(await read('document.querySelector(".issues-table .foot .num").textContent'), '51–52 of 52');
 await read('document.querySelector(".issues-table [data-key=after]").click(); screen.reading');
 assert.equal(await read('document.querySelector(".issues-table .foot .num").textContent'), '1–50 of 52');

 for (const [path, noun, view] of [['issues','issues','closed'], ['runs','runs','all']]) {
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

export async function designWeb(client) {
 const filters = designWebData();
 const mirror = {repo:'mirror/team/api'};
 filters.catalog.repositories.push(mirror);
 const closed = filters.lists.issues.issues.find(row => row.view === 'closed');
 filters.lists.issues.issues.unshift({...closed, id:901, ...mirror}, {...closed, view:'working', id:902, ...mirror});
 filters.lists.issues.milestones.unshift({id:72,title:'Mirror-only milestone',state:'open',counts:{closed:3,open:12},...mirror});
 filters.strictRepos = true;
 const focused = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:'('+designWebFixture+')('+JSON.stringify(filters)+')'});
 try { await closedRepositoryAndPriority(client); }
 finally { await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:focused.identifier}); }
 const fixture = designWebData();
 fixture.lists.issues.issues[0].repo = 'origin/team/warehouse-export';
 fixture.lists.runs.runs[1].message = 'Package the warehouse export and verify that the generated manifest matches the inventory.';
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:'('+designWebFixture+')('+JSON.stringify(fixture)+')'});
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
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Open194');
  await expect('document.querySelector(".combo b").textContent','High, Medium');
  await expect('document.querySelector(".combo .small").textContent','· 6 low hidden');
  await expect('document.querySelector(".tab:last-child").textContent','Closed51');
  await expect('document.querySelector(".list-pages .num").textContent','1–50 of 194');
  await expect('document.querySelector(".list-limit").textContent',' · first 200 of 206');
  await expect('designReads.filter(([kind,args])=>kind==="issues" && args.some(([key,value])=>key==="view" && value==="all") && !args.some(([key])=>key==="kind")).length',4);
  await expect('designReads.filter(([kind,args])=>kind==="issues" && args.some(([key,value])=>key==="view" && value==="all")).every(([,args])=>!args.some(([key])=>key==="priority"))',true);
  await expect('document.querySelector(".issues-rail .msr .num.b").textContent','194');
  await expect(`(() => {const target=document.querySelector(".list-card .scroll");target.focus();return target.dispatchEvent(new KeyboardEvent("keydown",{key:"ArrowRight",bubbles:true,cancelable:true}));})()`,true);
  await expect('document.querySelector(".list-pages .num").textContent','1–50 of 194');
  await expect('document.querySelector(".ttl").textContent','<b>Invoice & routing</b>');
  await expect('document.querySelector(".ttl b") === null && document.querySelector(".list-table").style.getPropertyValue("--columns").length > 0',true);
  await expect('document.querySelector(".list-table .row").getBoundingClientRect().height',37);
  await expect('document.querySelector(".list-card").getBoundingClientRect().top === document.querySelector(".list-rail").getBoundingClientRect().top',true);
  await action('document.querySelector(".list-pages button:last-child").click()');
  await expect('document.querySelector(".list-pages .num").textContent','51–100 of 194');
  await expect('designReads.filter(([kind,args])=>kind==="issues" && args.some(([key,value])=>key==="view" && value==="all") && !args.some(([key])=>key==="kind")).length',4);
  await action('document.querySelector(".list-pages button").click()');
  await expect('document.querySelector(".list-pages .num").textContent','1–50 of 194');
  await action('document.querySelector(".issues-rail .list-pages button:last-child").click()');
  await expect('document.querySelector(".issues-rail .list-pages .num").textContent','21–22 of 22');
  await action('document.querySelector(".issues-rail .list-pages button").click()');
  await action('document.querySelector(".msr").click()');
  await expect('new URL(location.href).searchParams.get("q")?.trim()','is:open pri:high,medium milestone:#7');
  await action('document.querySelector(".msr").click()');
  await action('document.querySelector(".tab[title^=Started]").click()');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Idle156');
  await action('document.querySelector(".tab").click()');
  await read('document.querySelector(".combo").click(); document.querySelector("#priority-options input:last-of-type").focus()');
  await read('scrollTo(0,340)');
  const menu = await read('({y:scrollY,key:document.activeElement.getAttribute("aria-label")})');
  const readsBeforeEvent = await read('designReads.length');
  await live();
  await expect('designReads.length',readsBeforeEvent + 5);
  await expect('({y:scrollY,key:document.activeElement.getAttribute("aria-label"),open:!document.querySelector("#priority-options").hidden})',{...menu,open:true});
  await eventDuringOpenRead(client);
  await read('document.activeElement.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true}))');
  await expect('document.activeElement.matches(".combo")',true);
  await read('document.body.dispatchEvent(new KeyboardEvent("keydown",{key:"/",bubbles:true}))');
  await expect('document.activeElement.id === "q" && !document.querySelector(".sugg").hidden',true);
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
  await expect('designReads.every(([kind,args])=>kind!=="issues" || !args.some(([key,value])=>key==="priority" && value==="none"))',true);
  await expect('document.querySelectorAll(".issues-table a.row").length',0);
  await expect('document.querySelector(".issues-rail .msr").textContent.includes("Milestone 23")',true);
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
  await client.loaded('/issues?q=is:backlog+pri:high','.issues-table .empty');
  await expect('document.querySelector(".combo .small").hidden',true);
  await client.loaded('/issues?q=is:backlog+pri:none','.issues-table .empty');
  await expect('document.querySelector(".issues-table .empty").textContent','Backlog is empty. Backlog is for issues nobody picks up unless asked.');
  await expect('document.querySelector(".combo b").textContent','None');
  await client.loaded('/issues?q=is:closed+pri:medium+agent:builder+label:ready+repo:api+milestone:%237','.issues-table a.row');
  await expect('document.querySelector(".list-note").textContent','Unavailable for Closed: Agent filtering.');
  await expect('document.querySelector(".issues-table .thead").textContent.includes("Last agent")',true);
  await expect('document.querySelector(".issues-table a.row").textContent.includes("builder@worker")',true);
  await expect('document.querySelector(".combo .small").hidden',true);
  await expect('document.querySelector(".ttl").textContent','Closed sample 0');
  await action('document.querySelector(".list-card .list-pages button:last-child").click()');
  await expect('document.querySelector(".ttl").textContent','Closed sample 50');
  await expect('designReads.filter(([kind,args])=>kind==="issues"&&args.some(([key,value])=>key==="view"&&value==="closed")).every(([,args])=>!args.some(([key])=>key==="agent"))',true);
  await client.loaded('/issues','.issues-table a.row');
  await loadingAndRetry(client);
  await client.loaded('/runs?q=is:all','.runs-table a.row');
  await expect('document.querySelector(".badge").title','Patched and resumed: passed, but not evidence');
  await expect('document.querySelectorAll(".runs-table .row .badge")[2].title','Resumed: passed, but not evidence');
  await expect('document.querySelectorAll(".runs-table .row")[2].lastChild.textContent','resumed, passed · not evidence');
  await action('document.querySelector(".list-pages button:last-child").click()');
  await expect('document.querySelector(".list-pages .num").textContent','51–60 of 607');
  await expect('designReads.filter(([kind])=>kind==="runs").at(-1)[1].find(([key])=>key==="before")?.[1]','run-49');
  await action('document.querySelector(".list-pages button").click()');
  await action('document.querySelector(".runs-rail .msr").click()');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:all repo:origin/team/api');
  await expect('new URL(document.querySelector(".runs-table a.row").href).pathname','/runs/22222222');
  await action('document.querySelector(".tab[title^=Failed]").click()');
  await expect('designReads.filter(([kind])=>kind==="runs").at(-1)[1].some(([key,value])=>key==="status"&&value==="failed")',true);
  await client.loaded('/runs?q=branch:fix%2Finvoice','.runs-table a.row');
  await expect('designReads.filter(([kind])=>kind==="runs").at(-1)[1].find(([key])=>key==="ref_glob")?.[1]','*fix/invoice*');
  await read('document.querySelector("#q").focus()');
  await expect('Array.from(document.querySelectorAll(".sugg .sk"),node=>node.textContent).includes("agent:")',false);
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
   for (const path of width === 1280 ? ['/issues'] : ['/issues','/runs','/repos','/status']) for (const palette of ['light','dark']) {
    await client.loaded(path,path === '/status' ? '.cfgrow' : '.list-table a.row');
    await read(`theme("${palette}")`);
    await expect('document.documentElement.scrollWidth <= innerWidth',true);
    if (path === '/issues') {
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
  return {views:4, viewports:3, themes:2};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
