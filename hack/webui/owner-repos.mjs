import {check} from './cdp.mjs';
export async function ownerRepos(client) {
 const results=[];
 for(const width of [1440,1100,400])for(const palette of ['dark','light']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs?view=all','.runs a.row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
  const picker=await client.evaluate(`({bars:main.querySelectorAll('.run-side .recent,.run-side .bar').length,headers:[...main.querySelectorAll('.run-side .head span')].map(n=>n.textContent),title:main.querySelector('.run-side .ms-title > span')?.textContent,titleLink:!!main.querySelector('.run-side .ms-title a'),history:document.querySelector('nav a[href^="/repos"]')?.getAttribute('href')})`);
  check(!picker.bars&&picker.headers.join()==='Repository,Runs'&&picker.title==='Repositories'&&!picker.titleLink&&picker.history?.startsWith('/repos'),'repository picker needs a plain title and navbar history link '+JSON.stringify(picker));
  const initial=await client.evaluate(`({order:[...main.querySelectorAll('.repo-toggle')].map(n=>n.dataset.repo),reads:uiFetches.filter(r=>r.path!='/api/events/wait').length})`);
  check(initial.order.length>=3,'repository toggle lines missing');
  const select=async repo=>{await client.evaluate(`main.querySelector('[data-repo="${repo}"]').click()`);await client.evaluate('screen.reading');};
  const metrics=()=>client.evaluate(`({order:[...main.querySelectorAll('.repo-toggle')].map(n=>n.dataset.repo),pressed:[...main.querySelectorAll('.repo-toggle[aria-pressed="true"]')].map(n=>n.dataset.repo),dim:main.querySelectorAll('.repo-dimmed').length,url:location.pathname+location.search,all:document.querySelector('[aria-label="Run views"] .all b')?.textContent,reset:!!main.querySelector('.repo-reset'),repos:screen.jumpData.runs.map(r=>r.repo),chips:main.querySelectorAll('.repo-chip').length,visibleChips:[...main.querySelectorAll('.repo-chip')].filter(n=>n.checkVisibility()).length,scopeHeight:main.querySelector('.run-scope').getBoundingClientRect().height})`);
  await select(initial.order[0]);let one=await metrics();
  check(one.pressed.join()===initial.order[0]&&one.dim===initial.order.length-1&&one.reset,'first selection did not dim other lines '+JSON.stringify(one));
  check(width<1100?one.visibleChips===1:one.visibleChips===0&&one.scopeHeight===0,'desktop selection repeats picker or phone loses chips '+JSON.stringify(one));
  // At phone widths the folded side's removable chip carries the selection.
  if(width<1100)await client.loaded(one.url,'.repo-chip');
  await select(initial.order[1]);let two=await metrics();
  check(two.pressed.length===2&&two.order.join()===initial.order.join()&&two.chips===2,'second selection hid or reordered lines '+JSON.stringify(two));
  check(two.repos.every(repo=>two.pressed.includes(repo)),'selected list includes another repository');
  const parity=await client.evaluate(`(async()=>{
   const q=new URLSearchParams({by_repo:'true'});for(const repo of ${JSON.stringify(two.pressed)})q.append('repos',repo);
   const all=await get('/api/runs/counts?'+q),held=await get('/api/runs/counts?'+q+'&held=true');
   const window='&since='+encodeURIComponent(new Date(Date.parse(all.server_time)-86400000).toISOString());
   const today=await get('/api/runs/counts?'+q+window),failures=await get('/api/runs/counts?'+q+window+'&latest=true');
   const tabs=Object.fromEntries([...document.querySelectorAll('[aria-label="Run views"] .ltab')].map(tab=>[tab.classList[1],Number(tab.querySelector('b').textContent)]));
   return {total:all.total,tabs,expected:{all:all.total,running:(all.queued||0)+(all.running||0)-(held.queued||0)-(held.running||0),held:held.held||0,failed:failures.failed||0,passed:today.passed||0}};
  })()`);
  check(parity.total===Number(two.all)&&Object.entries(parity.expected).every(([key,count])=>parity.tabs[key]===count),'selected tab counts differ from the shared CLI/API handler '+JSON.stringify(parity));
  const roundtrip=two.url;await client.loaded(roundtrip,'.runs a.row');let round=await metrics();
  check(round.pressed.join()===two.pressed.join(),'URL did not retain selection');
  if(width===400){await client.evaluate(`main.querySelector('.repo-chip').click()`);await client.evaluate('screen.reading');}else await select(initial.order[0]);let removed=await metrics();
  check(removed.pressed.join()===initial.order[1],'remove did not retain second repository');
  await client.evaluate(`main.querySelector('.repo-reset').click()`);await client.evaluate('screen.reading');let reset=await metrics();
  check(!reset.reset&&reset.dim===0&&reset.pressed.length===initial.order.length&&!new URL(reset.url,client.origin).searchParams.has('repos'),'Reset did not clear selection');
  const reads=await client.evaluate(`(async()=>{await screen.reading;const calls=[],original=fetch;window.fetch=(path,options)=>{calls.push(String(path));return original(path,options);};try{await screen.read();return calls.filter(path=>!path.includes('/events/wait'));}finally{window.fetch=original;}})()`);
  check(reads.length===5&&!reads.some(path=>path.includes('/api/repos')),'Runs refresh must use five reads without history '+JSON.stringify(reads));
  await client.loaded('/runs?view=all','.runs a.row');
  const refresh=await client.evaluate(`uiFetches.filter(r=>r.path!='/api/events/wait').length`);
  check(refresh===initial.reads,'refresh read count changed '+JSON.stringify({initial:initial.reads,refresh,reads}));
  if(width===1440){
   await client.evaluate(`main.querySelector('.repo-toggle').focus()`);
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});await client.evaluate('screen.reading');
   check((await metrics()).pressed.length===1,'repository line is not a keyboard toggle');
  }
  results.push({width,palette,one,two,removed,reset,refresh,parity});
 }
 // Legacy bare-name URLs use the server's canonical selector for all UI state.
 for(const selector of ['repo=api','repo=origin%2Fteam%2Fapi']) {
  await client.loaded('/runs?view=all&'+selector,'.runs a.row');
  const resolved=await client.evaluate(`({pressed:[...main.querySelectorAll('.repo-toggle[aria-pressed="true"]')].map(n=>n.dataset.repo),count:Number(main.querySelector('.ltab.all b').textContent),repos:screen.jumpData.runs.map(r=>r.repo),chip:main.querySelector('.repo-chip')?.getAttribute('aria-label')})`);
  check(resolved.pressed.join()==='origin/team/api'&&resolved.count===2&&resolved.repos.every(r=>r==='origin/team/api')&&resolved.chip==='Remove origin/team/api','bare/canonical selector changes counts or picker '+JSON.stringify(resolved));
 }
 const recovered=await client.evaluate(`(async()=>{
  const original=fetch;let catalogReads=0;
  window.fetch=(path,options)=>{
   if(String(path).includes('/api/repos?names_only=true')&&++catalogReads===1)return Promise.resolve(new Response(JSON.stringify({reason:'discovery temporarily unavailable',remedy:'Reload the page.'}),{status:503,headers:{'Content-Type':'application/json'}}));
   return original(path,options);
  };
  try {await route();const firstRows=main.querySelectorAll('.runs a.row').length;await screen.read();return {firstRows,rows:main.querySelectorAll('.runs a.row').length,catalogReads};}
  finally {window.fetch=original;}
 })()`);
 check(recovered.firstRows===0&&recovered.rows>0&&recovered.catalogReads===2,'repository discovery did not recover on the next refresh '+JSON.stringify(recovered));
 results.push({recovered});
 return results;
}
