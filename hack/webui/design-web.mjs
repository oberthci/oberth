import assert from 'node:assert/strict';
import {deadline} from './cdp.mjs';

export function designWebFixture(data) {
 const fetchNative = window.fetch;
 const reply = value => new Response(JSON.stringify(value), {headers:{'Content-Type':'application/json'}});
 window.designReads = [];
 window.designEvents = [];
 window.fetch = (path, options = {}) => {
  const {pathname, searchParams} = new URL(path, location.href);
  if (pathname === '/api/events/wait') {
   return new Promise((resolve, reject) => {
    const signal = options.signal;
    if (signal?.aborted) { reject(signal.reason); return; }
    const emit = () => resolve(reply({events:[{kind:'issue.changed'}], next_after_id:1}));
    window.designEvents.push(emit);
    signal?.addEventListener('abort', () => {
     window.designEvents = window.designEvents.filter(next => next !== emit);
     reject(signal.reason);
    }, {once:true});
   });
  }
  if (pathname === '/api/status') return Promise.resolve(reply(data.status));
  if (pathname === '/api/runs/counts') return Promise.resolve(reply(data.today));
  if (pathname === '/api/repos' && searchParams.has('names_only')) return Promise.resolve(reply(data.catalog));
  if (pathname === '/api/issues' && !searchParams.has('workspace')) return Promise.resolve(reply({agents:{count:data.online}}));
  const kind = pathname.slice(5);
  if (!Object.hasOwn(data.lists, kind)) return fetchNative(path, options);
  window.designReads.push([kind, [...searchParams]]);
  const sample = data.lists[kind], view = searchParams.get('view');
  if (kind === 'repos') {
   return Promise.resolve(reply({...sample, repositories:sample.repositories.filter(repo => !repo.archived || searchParams.get('archived') === 'include')}));
  }
  const filters = row => {
   const query = searchParams.get('query');
   const label = searchParams.getAll('label');
   const repo = searchParams.getAll('repo');
   const branch = searchParams.get('branch');
   const agent = searchParams.get('agent');
   const scopes = searchParams.get('upstreams');
   const milestones = searchParams.getAll('milestones');
   return (!query || query.split(/\s+/).every(word => Object.values(row).join(' ').toLowerCase().includes(word.toLowerCase()))) &&
    (scopes === null || !row.repo || scopes.split(',').includes(row.repo.split('/')[0])) &&
    (!milestones.length && !searchParams.get('unassigned') || milestones.some(id => row.milestones?.includes(Number(id))) ||
     searchParams.get('unassigned') === 'true' && !row.milestones?.length) &&
    (!repo.length || repo.includes(row.repo) || repo.includes(row.repo?.split('/').at(-1))) &&
    (!branch || row.ref?.includes(branch)) && (!agent || (row.agent || '').includes(agent)) &&
    label.every(text => row.labels?.some(value => value.toLowerCase().includes(text)));
  };
  const rows = sample.pages?.[view] ?? sample[kind];
  const scoped = rows.filter(filters).filter(row => {
   if (kind === 'runs') return view === 'all' || (view === 'held' ? row.held : view.replace('-today','') === row.status);
   const priority = searchParams.get('priority');
   return (view === 'open' ? ['in-progress','idle','todo'].includes(row.view) : row.view === view) &&
    (view === 'backlog' || !priority || priority.split(',').includes(row.priority));
  });
  const result = {...sample, [kind]:scoped, offset:0, total:sample.total ?? scoped.length};
  delete result.pages;
  if (searchParams.has('before')) {
   result.offset = 50;
   result[kind] = scoped.slice(50,100);
   result.next_after = 'newer';
   delete result.next_before;
   delete result.next_cursor;
  } else result[kind] = scoped.slice(0,50);
  if (kind === 'issues') {
   if (searchParams.has('milestone_before')) {
    result.milestones = sample.milestones.filter(item => item.state !== 'closed').slice(20);
    result.milestones_offset = 20;
    result.milestone_next_after = '20';
    delete result.milestone_next_before;
   } else if (searchParams.get('milestone_state') === 'closed') {
    result.milestones = sample.milestones.filter(item => item.state === 'closed');
   } else result.milestones = sample.milestones.filter(item => item.state !== 'closed').slice(0,20);
  }
  return Promise.resolve(reply(result));
 };
}

export function designWebData() {
 const at = new Date(Date.parse('2026-11-16T20:22:00Z') - 19 * 60_000).toISOString();
 const issues = Array.from({length:60}, (_, i) => ({
  id:101+i, title:i === 0 ? '<b>Invoice & routing</b>' : 'Invoice routing '+i, short_title:i === 0 ? '<b>Invoice & routing</b>' : '',
  priority:'medium', labels:['ready & safe'], view:i === 0 ? 'in-progress' : 'idle', repo:'origin/team/api', milestones:[7],
  agent:'builder', host:'worker', updated_at:at, idle_since:at, worked_seconds:1260, lease_seconds:6000, lease_expires_at:'2026-11-16T21:40:00Z'
 }));
 issues.push({id:210, title:'Later', priority:'backlog', view:'backlog', updated_at:at, labels:[], milestones:[]});
 const milestones = Array.from({length:23}, (_, i) => ({id:7+i, title:'Milestone '+(i+1), parent:i > 0 ? 7 : 0, state:i === 22 ? 'closed' : 'open', count:60-i, done:2, total:10}));
 const runs = Array.from({length:60}, (_, i) => ({
  id:i === 0 ? '22222222' : 'run-'+i, repo:'origin/team/api', ref:'refs/heads/fix/invoice',
  status:i === 0 ? 'passed' : 'running', patched:i === 0, agent:'builder', created_at:at, started_at:at,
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
  lists:{
   issues:{issues, total:128, next_before:150, counts:{views:{open:128, 'in-progress':1, idle:127, backlog:1, closed:1789},
    priorities:{high:21, medium:107, low:6}}, milestones, milestones_offset:0, milestones_total:22, milestone_next_before:26,
    unassigned_count:4, suggestions:{labels:['ready & safe'], agents:['builder'], repos:['origin/team/api']}},
   runs:{runs, total:607, next_cursor:'older', counts:{views:{all:607, running:59, held:0, 'failed-today':2, 'passed-today':10},
    repositories:{'origin/team/api':606, 'mirror/team/docs':1}}, suggestions:{repos:['origin/team/api'], agents:['builder']}},
   repos:{repositories}
  }};
}
export async function designWeb(client) {
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:'('+designWebFixture+')('+JSON.stringify(designWebData())+')'});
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
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Open128');
  await expect('document.querySelector(".combo b").textContent','High, Medium');
  await expect('document.querySelector(".combo .small").textContent','· 6 low hidden');
  await expect('document.querySelector(".list-pages .num").textContent','1-50 of 128');
  await expect('document.querySelector(".ttl").textContent','<b>Invoice & routing</b>');
  await expect('document.querySelector(".ttl b") === null && document.querySelector(".list-table").style.getPropertyValue("--columns").length > 0',true);
  await expect('document.querySelector(".list-table .row").getBoundingClientRect().height',37);
  await expect('document.querySelector(".list-card").getBoundingClientRect().top === document.querySelector(".list-rail").getBoundingClientRect().top',true);
  await action('document.querySelector(".list-pages button:last-child").click()');
  await expect('document.querySelector(".list-pages .num").textContent','51-60 of 128');
  await action('document.querySelector(".list-pages button").click()');
  await expect('document.querySelector(".list-pages .num").textContent','1-50 of 128');
  await action('document.querySelector(".issues-rail .list-pages button:last-child").click()');
  await expect('document.querySelector(".issues-rail .list-pages .num").textContent','21-22 of 22');
  await action('document.querySelector(".issues-rail .list-pages button").click()');
  await action('document.querySelector(".msr").click()');
  await expect('new URL(location.href).searchParams.get("q")?.trim()','is:open pri:high,medium milestone:#7');
  await action('document.querySelector(".msr").click()');
  await action('document.querySelector(".tab[title^=Started]").click()');
  await expect('document.querySelector(".tab[aria-current=page]").textContent','Idle127');
  await action('document.querySelector(".tab").click()');
  await read('document.querySelector(".combo").click(); document.querySelector("#priority-options input:last-of-type").focus()');
  await read('scrollTo(0,340)');
  const menu = await read('({y:scrollY,key:document.activeElement.getAttribute("aria-label")})');
  await live();
  await expect('({y:scrollY,key:document.activeElement.getAttribute("aria-label"),open:!document.querySelector("#priority-options").hidden})',{...menu,open:true});
  await read('document.activeElement.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true}))');
  await expect('document.activeElement.matches(".combo")',true);
  await read('document.body.dispatchEvent(new KeyboardEvent("keydown",{key:"/",bubbles:true}))');
  await expect('document.activeElement.id === "q" && !document.querySelector(".sugg").hidden',true);
  await action('document.querySelector(".sv[data-key^=label]").click()');
  await expect('new URL(location.href).searchParams.get("q").includes(\'label:"ready & safe"\')',true);
  await read('const q=document.querySelector("#q"); q.value="is:open pri:high,medium invo"; q.setSelectionRange(25,27); q.dispatchEvent(new Event("input",{bubbles:true}));');
  await read('refresh(screen)');
  await deadline('read typed query', () => read(`new Promise(resolve => {
   const found=()=>!screen.filterPending && screen.reading===null;
   const tick=()=>found()?resolve():requestAnimationFrame(tick); tick();
  })`));
  await expect('({value:q.value,start:q.selectionStart,end:q.selectionEnd,focus:document.activeElement===q})',
   {value:'is:open pri:high,medium invo',start:25,end:27,focus:true});
  await expect('Array.from(new URL(location.href).searchParams.keys())',['q']);
  await expect('designReads.at(-1)[1].some(([key,value])=>key==="query"&&value==="invo")',true);
  await client.loaded('/issues?q=is:open+pri:none+milestones:closed','.list-card .empty');
  await expect('Object.fromEntries(designReads.at(-1)[1].filter(([key])=>["priority","milestone_state"].includes(key)))', {priority:'none',milestone_state:'closed'});
  await expect('document.querySelectorAll(".issues-table a.row").length',0);
  await expect('document.querySelector(".issues-rail .msr").textContent.includes("Milestone 23")',true);
  await client.loaded('/issues?q=is:backlog+pri:none','.issues-table a.row');
  await expect('document.querySelector(".issues-table a.row .ttl").textContent','Later');
  await expect('document.querySelector(".combo b").textContent','None');
  await client.loaded('/runs?q=is:all','.runs-table a.row');
  await expect('document.querySelector(".badge").title','Patched and resumed: passed, but not evidence');
  await action('document.querySelector(".list-pages button:last-child").click()');
  await expect('document.querySelector(".list-pages .num").textContent','51-60 of 607');
  await expect('designReads.at(-1)[1].find(([key])=>key==="before")?.[1]','older');
  await action('document.querySelector(".list-pages button").click()');
  await action('document.querySelector(".runs-rail .msr").click()');
  await expect('new URL(location.href).searchParams.get("q").trim()','is:all repo:origin/team/api');
  await expect('new URL(document.querySelector(".runs-table a.row").href).pathname','/runs/22222222');
  await action('document.querySelector(".tab[title^=Failed]").click()');
  await expect('designReads.at(-1)[1].some(([key,value])=>key==="view"&&value==="failed-today")',true);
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
  for (const [width,height] of [[1480,900],[390,844]]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
   for (const path of ['/issues','/runs','/repos','/status']) for (const palette of ['light','dark']) {
    await client.loaded(path,path === '/status' ? '.cfgrow' : '.list-table a.row');
    await read(`theme("${palette}")`);
    await expect('document.documentElement.scrollWidth === innerWidth',true);
    if (width === 390 && path !== '/status') {
     await expect('getComputedStyle(document.querySelector(".list-card .scroll")).overflowX','auto');
     await expect('document.querySelector(".list-card .scroll").scrollWidth > document.querySelector(".list-card .scroll").clientWidth',true);
    }
    if (width === 390 && ['/issues','/runs'].includes(path)) await expect('document.querySelector(".list-rail").getBoundingClientRect().top > document.querySelector(".list-card").getBoundingClientRect().bottom',true);
   }
  }
  return {views:4, viewports:2, themes:2};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
