import {check} from './cdp.mjs';
export async function ownerRepos(client) {
 const results=[];
 for(const width of [1440,1100,400])for(const palette of ['dark','light']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs?view=all','.runs a.row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
  const picker=await client.evaluate(`({bars:main.querySelectorAll('.run-side .recent,.run-side .bar').length,headers:[...main.querySelectorAll('.run-side .head span')].map(n=>n.textContent),link:main.querySelector('.run-side .ms-title a')?.getAttribute('href')})`);
  check(!picker.bars&&picker.headers.join()==='Repository,Runs'&&picker.link?.startsWith('/repos'),'repository picker repeats history or misses history link '+JSON.stringify(picker));
  const initial=await client.evaluate(`({order:[...main.querySelectorAll('.repo-toggle')].map(n=>n.dataset.repo),reads:uiFetches.filter(r=>r.path!='/api/events/wait').length})`);
  check(initial.order.length>=3,'repository toggle lines missing');
  const select=async repo=>{await client.evaluate(`main.querySelector('[data-repo="${repo}"]').click()`);await client.evaluate('screen.reading');};
  const metrics=()=>client.evaluate(`({order:[...main.querySelectorAll('.repo-toggle')].map(n=>n.dataset.repo),pressed:[...main.querySelectorAll('.repo-toggle[aria-pressed="true"]')].map(n=>n.dataset.repo),dim:main.querySelectorAll('.repo-dimmed').length,url:location.pathname+location.search,all:document.querySelector('[aria-label="Run views"] .all b')?.textContent,reset:!!main.querySelector('.repo-reset'),repos:screen.jumpData.runs.map(r=>r.repo),chips:main.querySelectorAll('.repo-chip').length})`);
  await select(initial.order[0]);let one=await metrics();
  check(one.pressed.join()===initial.order[0]&&one.dim===initial.order.length-1&&one.reset,'first selection did not dim other lines '+JSON.stringify(one));
  // At phone widths the folded side's removable chip carries the selection.
  if(width<1100)await client.loaded(one.url,'.repo-chip');
  await select(initial.order[1]);let two=await metrics();
  check(two.pressed.length===2&&two.order.join()===initial.order.join()&&two.chips===2,'second selection hid or reordered lines '+JSON.stringify(two));
  check(two.repos.every(repo=>two.pressed.includes(repo)),'selected list includes another repository');
  const parity=await client.evaluate(`(async()=>{
   const q=new URLSearchParams({by_repo:'true'});for(const repo of ${JSON.stringify(two.pressed)})q.append('repos',repo);
   const all=await get('/api/runs/counts?'+q),held=await get('/api/runs/counts?'+q+'&held=true'),today=await get('/api/runs/counts?'+q+'&since='+encodeURIComponent(new Date(Date.parse(all.server_time)-86400000).toISOString()));
   const tabs=Object.fromEntries([...document.querySelectorAll('[aria-label="Run views"] .ltab')].map(tab=>[tab.classList[1],Number(tab.querySelector('b').textContent)]));
   return {total:all.total,tabs,expected:{all:all.total,running:(all.queued||0)+(all.running||0)-(held.queued||0)-(held.running||0),held:held.held||0,failed:today.failed||0,passed:today.passed||0}};
  })()`);
  check(parity.total===Number(two.all)&&Object.entries(parity.expected).every(([key,count])=>parity.tabs[key]===count),'selected tab counts differ from the shared CLI/API handler '+JSON.stringify(parity));
  const roundtrip=two.url;await client.loaded(roundtrip,'.runs a.row');let round=await metrics();
  check(round.pressed.join()===two.pressed.join(),'URL did not retain selection');
  if(width===400){await client.evaluate(`main.querySelector('.repo-chip').click()`);await client.evaluate('screen.reading');}else await select(initial.order[0]);let removed=await metrics();
  check(removed.pressed.join()===initial.order[1],'remove did not retain second repository');
  await client.evaluate(`main.querySelector('.repo-reset').click()`);await client.evaluate('screen.reading');let reset=await metrics();
  check(!reset.reset&&reset.dim===0&&reset.pressed.length===initial.order.length&&!new URL(reset.url,client.origin).searchParams.has('repos'),'Reset did not clear selection');
  const reads=await client.evaluate(`(async()=>{await screen.reading;const calls=[],original=fetch;window.fetch=(path,options)=>{calls.push(String(path));return original(path,options);};try{await screen.read();return calls.filter(path=>!path.includes('/events/wait'));}finally{window.fetch=original;}})()`);
  check(reads.length===4&&!reads.some(path=>path.includes('/api/repos')),'Runs refresh must use four reads without history '+JSON.stringify(reads));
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
 return results;
}
