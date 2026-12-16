import {headerGlyphs} from './header-glyphs.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {fixtureIssueCounts,fixtureIssueView} from './workspace-fixture.mjs';
import {writeFile} from 'node:fs/promises';
import {check,deadline,step} from './cdp.mjs';

// Exercise the rendered views and real query wire, including direct links. Each
// case can run alone for a removal control: --upstream-case=<name>.
export async function upstreams(client) {
 const results=[],only=process.argv.find(arg=>arg.startsWith('--upstream-case='))?.split('=')[1];
 const evaluate=client.evaluate;
 await client.loaded('/runs?upstreams=*','header:not([hidden]), #signin:not([hidden])');
 await evaluate(`localStorage.setItem('oberth.token',${JSON.stringify(client.token)});localStorage.removeItem('oberth.upstreams');theme('dark')`);
 const runURL=path=>{if(!path.startsWith('/runs')||path.startsWith('/runs/'))return path;const url=new URL(path,'http://test');url.searchParams.set('view','all');return url.pathname+url.search;};
 const ready=async(path,selector)=>{path=runURL(path);await evaluate(`localStorage.removeItem('oberth.upstreams')`);await client.loaded(path,selector);};
 const settled=expression=>deadline('upstream view',()=>evaluate(`new Promise(resolve=>{const test=()=>{if(!(${expression}))return;observer.disconnect();resolve();};const observer=new MutationObserver(test);observer.observe(document.body,{subtree:true,childList:true,attributes:true});test();})`));
 const test=async(name,task)=>{if(only&&only!==name)return;step('upstream '+name);await task();results.push(name);};
 await test('header-glyphs',async()=>{results.push(await headerGlyphs(client));});
 await test('discovery',async()=>{
  await ready('/runs','.runs a.row');
  const names=await evaluate(`Array.from(document.querySelectorAll('#upstream-options label')).map(label=>label.textContent)`);
  check(JSON.stringify(names)==='["empty 0","mirror 1","origin 2"]','upstream names did not come from server discovery, including the upstream without repositories '+JSON.stringify(names));
 });
 await test('single-filter',async()=>{
  await ready('/repos?view=all&upstreams=*','.repos a.row');
  check(await evaluate(`!document.querySelector('.repository-workspace aside')&&document.querySelector('.repos').getBoundingClientRect().width>=document.querySelector('.repository-workspace').getBoundingClientRect().width-4`),'Repositories still has a side filter');
  const counts=await evaluate(`Array.from(document.querySelectorAll('#upstream-options label')).map(label=>({text:label.textContent,key:label.querySelector('input').dataset.key}))`);
  for(const path of ['/runs?view=all&upstreams=*','/issues?view=all&upstreams=*','/repos?view=all&archived=include&upstreams=*']) {
   await ready(path,'#main .row');
   const current=await evaluate(`Array.from(document.querySelectorAll('#upstream-options label')).map(label=>({text:label.textContent,key:label.querySelector('input').dataset.key}))`);
   check(JSON.stringify(current)===JSON.stringify(counts),'picker counts must exclude archived repositories on every page '+JSON.stringify({path,current,counts}));
  }
  check(await evaluate(`(async()=>{const page=await get('/api/repos?names_only=true&archived=include',screen.controller.signal);return page.repositories.some(repo=>repo.archived);})()`),'example must include an archived repository');
  for(const item of counts) {
   await ready('/repos?view=all&upstreams='+item.key,'.repos');
   check(await evaluate(`document.querySelectorAll('.repos a.row').length`)===Number(item.text.split(' ').at(-1)),'picker count differs from Repositories '+JSON.stringify(item));
  }
  await ready('/status','.server-facts');
  check(await evaluate(`!document.querySelector('#upstream-picker').checkVisibility()&&!document.querySelector('main').textContent.includes('All authorized repositories')`),'Status shows a filter or scope note');
  check(await evaluate(`(()=>{const fact=[...document.querySelectorAll('.server-facts .row')].find(row=>row.firstElementChild.textContent==='Repositories').textContent;const setting=[...document.querySelectorAll('.setting-row')].find(row=>row.firstElementChild.textContent==='registered upstreams').children[1].textContent;return fact.endsWith(setting+' upstreams');})()`),'Status upstream count differs from configuration');
 });
 await test('global',async()=>{
  const selected=async expected=>{
   await settled(`document.querySelectorAll('#upstream-options input').length===3`);
   const state=await evaluate(`({pickers:document.querySelectorAll('#upstream-picker').length,query:new URLSearchParams(location.search).get('upstreams'),saved:localStorage.getItem('oberth.upstreams'),checked:Array.from(document.querySelectorAll('#upstream-options input:checked')).map(input=>input.dataset.key)})`);
   check(state.pickers===1&&state.query===expected&&state.saved===expected&&state.checked.join(',')===expected,'global upstream choice differs between URL, storage and header '+JSON.stringify(state));
  };
  const visit=async(path,selector)=>{
   await evaluate(`document.querySelector('nav a[href^="${path.split('?')[0]}"]').click()`);
   await settled(`!!document.querySelector(${JSON.stringify(selector)})`);
   if(path==='/runs'){await evaluate(`document.querySelector('.ltab.all').click()`);await settled(`new URLSearchParams(location.search).get('view')==='all'&&!!document.querySelector('.runs a.row')`);}
   if(path==='/repos?view=all') {
    await evaluate(`document.querySelector('.ltab.all').click()`);
    await settled(`!!document.querySelector('.ltab.all[aria-current="page"]')&&!!document.querySelector('.repos a.row')`);
   }
  };
  const issuesMatch=async upstream=>{await evaluate(`document.querySelector('.ltab.all').click()`);await settled(`!!document.querySelector('.ltab.all[aria-current="page"]')&&!!document.querySelector('.issues a.row')`);check(await evaluate(`(()=>{const places=Array.from(document.querySelectorAll('.issues a.row .place')).map(node=>node.title);const ids=Array.from(document.querySelectorAll('.issues a.row')).map(row=>Number(row.dataset.key)),expected=Array.from({length:72},(_,i)=>i+1).filter(id=>id%9!==3&&(id%5===4||('${upstream}'==='mirror'?id%5===2:id%5!==2))).reverse().slice(0,50);return JSON.stringify(ids)===JSON.stringify(expected)&&places.some(place=>place.startsWith('${upstream}/'))&&places.every(place=>place==='—'||place.startsWith('${upstream}/'));})()`),'issues did not use the global upstream choice');};
  await ready('/runs?upstreams=*','.runs a.row');
  await evaluate(`document.querySelector('#upstream-toggle').click();Array.from(document.querySelectorAll('#upstream-options button')).find(button=>button.textContent==='None').click()`);
  await settled(`!!document.querySelector('.runs .empty')`);
  await evaluate(`document.querySelector('#upstream-options input[data-key="mirror"]').click()`);
  await settled(`!!document.querySelector('.runs a.row')`);
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await selected('mirror');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===1&&document.querySelector('.runs .repo').title==='mirror/tools/cli'`),'run list did not use the global choice');
  await visit('/repos?view=all','.repos a.row');await selected('mirror');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===1&&document.querySelector('.repos a.row').dataset.key==='mirror/tools/cli'`),'repository page lost the global choice');
  await visit('/issues','.issues a.row');await selected('mirror');await issuesMatch('mirror');
  await visit('/status','.server-facts');await selected('mirror');
  check(await evaluate(`document.querySelector('.server-facts').textContent.includes('Repositories3, 3 upstreams')`),'server overview followed the upstream picker');
  await visit('/issues','.issues a.row');
  await evaluate(`document.querySelector('#upstream-toggle').click();document.querySelector('#upstream-options input[data-key="origin"]').click()`);
  await settled(`!!document.querySelector('.issues a.row')`);
  await selected('mirror,origin');
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await visit('/runs','.runs a.row');await selected('mirror,origin');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===4`),'global union did not include both upstreams in Runs');
  await visit('/repos?view=all','.repos a.row');await selected('mirror,origin');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===3`),'global union did not include both upstreams in Repositories');
  await visit('/issues','.issues a.row');await selected('mirror,origin');
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await evaluate(`document.querySelector('#upstream-options input[data-key="mirror"]').click()`);
  await settled(`!!document.querySelector('.issues a.row')`);
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await selected('origin');await issuesMatch('origin');
  await visit('/runs','.runs a.row');await selected('origin');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===3&&Array.from(document.querySelectorAll('.runs .repo')).every(node=>node.title.startsWith('origin/'))`),'choice made on Issues did not filter Runs');
  await visit('/repos?view=all','.repos a.row');await selected('origin');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===2&&Array.from(document.querySelectorAll('.repos a.row')).every(node=>node.dataset.key.startsWith('origin/'))`),'choice made on Issues did not filter Repositories');
  await visit('/status','.server-facts');await selected('origin');
  check(await evaluate(`document.querySelector('.server-facts').textContent.includes('Repositories3, 3 upstreams')`),'server overview followed the Issues picker');
  await client.loaded('/issues','.issues a.row');await selected('origin');await issuesMatch('origin');
  await client.loaded('/repos?view=all&upstreams=mirror','.repos a.row');await selected('mirror');
  await visit('/runs','.runs a.row');await selected('mirror');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===1`),'incoming shared URL did not replace the global choice');
 });
 await test('single_selector',async()=>{
  const audit=async()=>{
   const state=await evaluate(`(()=>{
    const picker=document.querySelector('#upstream-picker'),names=Array.from(picker.querySelectorAll('input')).map(node=>node.dataset.key);
    const label=node=>[node.id,node.name,node.getAttribute('aria-label'),node.title,...Array.from(node.labels||[]).map(label=>Array.from(label.childNodes).filter(child=>child.nodeType===3).map(child=>child.textContent).join('')),node.tagName==='BUTTON'?node.textContent:''].join(' ').trim();
    const duplicates=Array.from(document.querySelectorAll('input,select,button,[role=combobox],[role=checkbox]')).filter(node=>!picker.contains(node)&&!node.matches('.repo-group')).filter(node=>/(?:^|[^a-z])(?:upstreams?|forges?)(?:[^a-z]|$)/i.test(label(node))||(!node.closest('.log')&&((node.tagName==='SELECT'&&Array.from(node.options).some(option=>names.includes(option.value)))||(node.type==='checkbox'&&names.includes(node.value))))).map(label);
    return {pickers:document.querySelectorAll('#upstream-picker').length,duplicates,query:new URLSearchParams(location.search).get('upstreams'),saved:localStorage.getItem('oberth.upstreams')};
   })()`);
   check(state.pickers===1&&!state.duplicates.length,'duplicate upstream or forge chooser '+JSON.stringify(state));
   check(state.query==='origin'&&state.saved==='origin','another filter changed the global upstream choice '+JSON.stringify(state));
  };
  await ready('/runs?upstreams=origin&ref=refs%2Fheads%2Ffix-login','.runs a.row');await audit();
  const before=await evaluate(`document.querySelectorAll('.runs a.row').length`);
  check(await evaluate(`document.querySelectorAll('.repo-toggle').length===3&&document.querySelectorAll('.runs a.row').length===${before}`),'repository lines changed run data');await audit();
  await evaluate(`document.querySelector('.ltab.failed').click()`);
  await settled(`new URLSearchParams(location.search).get('view')==='failed'&&!!document.querySelector('.runs a.row')`);
  await audit();
  check(await evaluate(`new URLSearchParams(location.search).get('ref')==='refs/heads/fix-login'`),'status filter removed the branch filter');
  await evaluate(`document.querySelector('.run-side > .repo-toggle').click()`);
  await settled(`new URLSearchParams(location.search).get('repos')==='origin/team/api'&&!!document.querySelector('.runs a.row')`);await audit();
  check(await evaluate(`new URLSearchParams(location.search).get('ref')==='refs/heads/fix-login'&&new URLSearchParams(location.search).get('view')==='failed'`),'repository filter removed branch or status');
  await client.loaded('/repos?view=all&upstreams=origin','.repos a.row');await audit();
  await evaluate(`document.querySelector('main input[type=checkbox]').click()`);
  await settled(`new URLSearchParams(location.search).get('archived')==='include'&&!!document.querySelector('.repos a.row')`);await audit();
  await client.loaded('/issues?view=all&upstreams=origin','.issues a.row');await audit();
  await evaluate(`document.querySelector('.ltab.working').click()`);
  await settled(`new URLSearchParams(location.search).get('view')==='working'&&!!document.querySelector('.issues a.row')`);await audit();
  await evaluate(`document.querySelector('.ltab.all').click()`);
  await settled(`new URLSearchParams(location.search).get('view')==='all'&&!!document.querySelector('.issues a.row')`);
  await evaluate(`const search=document.querySelector('.list-filter input');search.focus();search.value='cache';search.dispatchEvent(new Event('input',{bubbles:true}));`);
  await settled(`new URLSearchParams(location.search).get('query')==='cache'&&!!document.querySelector('.issues a.row')&&Array.from(document.querySelectorAll('.issues .title')).every(node=>node.textContent.toLowerCase().includes('cache'))`);await audit();
  await client.loaded('/status?upstreams=origin','.server-facts');await audit();
  await client.loaded('/runs/33333333?upstreams=origin','.terminal pre');await audit();
  check(await evaluate(`!!document.querySelector('.step-attempt select[aria-label="Attempt"]')`),'attempt selector missing');
  await client.loaded('/issues/41?upstreams=origin','.issue h1');await audit();
 });
 await test('runs',async()=>{
  const mark=client.requests.length;
  await ready('/runs?upstreams=origin','.runs a.row');
  const rows=await evaluate(`({runs:Array.from(document.querySelectorAll('.runs a.row .repo')).map(node=>node.title),repos:Array.from(document.querySelectorAll('.run-side .repo-toggle')).map(node=>node.title)})`);
  check(rows.runs.length===3&&rows.runs.every(repo=>repo.startsWith('origin/'))&&rows.repos.length===3,'hidden upstream remained in runs or repository filters '+JSON.stringify(rows));
  check(client.requests.slice(mark).some(request=>request.path==='/api/runs'&&new URL(request.url).searchParams.get('upstreams')==='origin'),'run list did not filter on the server');
  await ready('/runs?upstreams=mirror','.runs a.row');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===1&&document.querySelector('.runs a.row .repo').title==='mirror/tools/cli'`),'reverse upstream selection did not filter runs');
  await ready('/runs?upstreams=*&repos=origin/team/api,mirror/tools/cli','.runs a.row');
  await evaluate(`chooseUpstreams(['mirror'])`);await settled(`document.querySelectorAll('.runs a.row').length===1`);
  check(await evaluate(`new URLSearchParams(location.search).get('repos')==='mirror/tools/cli'&&document.querySelector('.runs .repo').title==='mirror/tools/cli'`),'upstream change retained a hidden canonical repository');
 });
 await test('paging',async()=>{
  const names=Array.from({length:33},(_,index)=>'source'+index);
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`const unfilteredFetch=window.fetch;window.fetch=async(path,options)=>{
   if(path.startsWith('/api/repos?'))return new Response(JSON.stringify({upstreams:${JSON.stringify(names)}.map(name=>({name})),repositories:[{repo:'source0/team/api'}]}));
   const response=await unfilteredFetch(path,options);
   if(!path.startsWith('/api/runs?'))return response;
   const page=await response.json(),older=new URL(path,location.href).searchParams.has('before');
   page.runs=[{...page.runs[0],repo:older?'source0/team/api':'hidden/team/api'}];page.next_cursor=older?null:'older';
   return new Response(JSON.stringify(page));
  };`});
  try {
   const mark=client.requests.length;
   await ready('/runs?upstreams='+names.join(','),'.run-pages .pages a[aria-keyshortcuts="ArrowRight"]');
   check(await evaluate(`!!document.querySelector('.runs .empty')&&!document.querySelector('.runs a.row')`),'empty filtered page included hidden runs');
   check(client.requests.slice(mark).filter(request=>request.path==='/api/runs').every(request=>!new URL(request.url).searchParams.has('upstreams')),'large selection exceeded the API upstream limit');
   await evaluate(`document.querySelector('.run-pages .pages a[aria-keyshortcuts="ArrowRight"]').click()`);await settled(`!!document.querySelector('.runs a.row')`);
   check(await evaluate(`document.querySelector('.runs .repo').title==='source0/team/api'&&new URLSearchParams(location.search).get('upstreams').split(',').length===33`),'empty-page cursor lost the selected upstreams');
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 });
 await test('repos',async()=>{
  await ready('/repos?view=all&upstreams=mirror','.repos a.row');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===1&&document.querySelector('.repos a.row').dataset.key==='mirror/tools/cli'`),'repository page showed another upstream');
  await evaluate(`document.querySelector('main input').click()`);await settled(`document.querySelectorAll('.repos a.row').length===1`);
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='mirror'&&new URLSearchParams(location.search).get('archived')==='include'`),'archived toggle lost upstream choice');
 });
 await test('issues',async()=>{
  await ready('/issues?view=all&upstreams=origin','.issues a.row');
  const data=await evaluate(`({rows:Array.from(document.querySelectorAll('.issues a.row')).map(row=>({id:Number(row.dataset.key),place:row.querySelector('.place').title})),counts:{all:Number(document.querySelector('.ltab.all b').textContent),closed:Number(document.querySelector('.ltab.closed b').textContent)},position:document.querySelector('.pages .position').textContent})`);
  // The fixture uses origin for id%5 0,1,3; global is 4. Every ninth id at
  // remainder 3 is closed. Independent arithmetic checks all list totals.
  const visible=id=>id%5!==2,open=id=>id%9!==3;
  const ids=Array.from({length:72},(_,i)=>i+1).filter(id=>visible(id)&&open(id)).reverse();
  check(JSON.stringify(data.rows.map(row=>row.id))===JSON.stringify(ids.slice(0,50))&&data.rows.every(row=>!row.place.startsWith('mirror')),'issue metadata escaped upstream selection '+JSON.stringify(data));
  check(data.counts.all===ids.length&&data.counts.closed===Array.from({length:72},(_,i)=>i+1).filter(id=>visible(id)&&!open(id)).length&&data.position===`1-50 of ${ids.length}`,'issue counts or pager included hidden upstreams '+JSON.stringify(data));
  await evaluate(`document.querySelector('.pages a').click()`);await settled(`document.querySelector('.pages .position')?.textContent.startsWith('51-')`);
  check(await evaluate(`Array.from(document.querySelectorAll('.issues a.row')).every(row=>!row.querySelector('.place').title.startsWith('mirror'))&&new URLSearchParams(location.search).get('upstreams')==='origin'`),'issue paging lost upstream filter');
  await evaluate(`document.querySelector('.pages a').click()`);await settled(`document.querySelector('.pages .position')?.textContent.startsWith('1-50')`);
  await evaluate(`document.querySelector('.ltab.closed').click()`);await settled(`document.querySelector('.ltab.closed')?.getAttribute('aria-current')==='page'&&!!document.querySelector('.issues a.row')`);
  check(await evaluate(`Array.from(document.querySelectorAll('.issues a.row')).every(row=>Number(row.dataset.key)%9===3&&!row.querySelector('.state'))&&new URLSearchParams(location.search).get('upstreams')==='origin'`),'Closed issues lost upstream filter or regained redundant Status');
 });
 await test('details',async()=>{
  const mark=client.requests.length;
  await ready('/runs/33333333?upstreams=mirror','.run-head .empty');
  check(await evaluate(`!document.querySelector('.steps a.row,.terminal,.run-head .run-identity,.log-tools button')`),'hidden run kept steps, logs or hold controls');
  check(!client.requests.slice(mark).some(request=>{const value=request.body&&JSON.parse(request.body);return value?.params?.name==='run_hold_list';}),'hidden run read hold details');
  await ready('/issues/47?upstreams=origin','.issue .empty');
  check(await evaluate(`!document.querySelector('.issue h1,.issue-body')`),'direct hidden issue displayed its body');
  await ready('/runs/33333333?upstreams=origin','.steps a.row');
  await ready('/issues/41?upstreams=origin','.issue h1');
 });
 await test('counts',async()=>{
  await ready('/status?upstreams=mirror','.server-facts');
  const values=await evaluate(`Array.from(document.querySelectorAll('.server-facts .row')).map(node=>node.textContent)`);
  check(values.includes('Repositories3, 3 upstreams'),'server overview omitted authorized repositories '+JSON.stringify(values));
 });
 await test('persistence',async()=>{
  await ready('/runs','.runs a.row');
  await evaluate(`document.querySelector('#upstream-toggle').click();document.querySelector('#upstream-options input[data-key="mirror"]').click()`);
  await settled(`document.querySelectorAll('.runs a.row').length===3`);
  check(await evaluate(`localStorage.getItem('oberth.upstreams')==='empty,origin'`),'checkbox choice was not persisted');
  await client.loaded('/repos?view=all','.repos a.row');
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='empty,origin'&&document.querySelectorAll('.repos a.row').length===2`),'saved choice did not survive reload');
 });
 await test('url',async()=>{
  await evaluate(`localStorage.setItem('oberth.upstreams','mirror')`);
  await client.loaded('/runs?upstreams=origin&view=all','.runs a.row');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===3`),'URL did not override browser storage');
  const target=await evaluate(`document.querySelector('nav a[href^="/repos"]').getAttribute('href')`);
  check(target==='/repos?upstreams=origin','navigation link lost URL scope '+target);
  await evaluate(`document.querySelector('nav a[href^="/repos"]').click()`);await settled(`!!document.querySelector('.repos a.row')`);
  await evaluate(`document.querySelector('.ltab.all').click()`);await settled(`document.querySelectorAll('.repos a.row').length===2`);
  await evaluate(`chooseUpstreams(['mirror'])`);await settled(`document.querySelectorAll('.repos a.row').length===1`);
  await evaluate(`history.back()`);await settled(`document.querySelectorAll('.repos a.row').length===2`);
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='origin'`),'back did not restore URL selection');
  await ready('/runs?upstreams=*','.runs a.row');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===4&&Array.from(document.querySelectorAll('#upstream-options input')).every(input=>input.checked)`),'explicit all did not round-trip');
  await ready('/runs','.runs a.row');
  await evaluate(`chooseUpstreams(['mirror'])`);await settled(`document.querySelectorAll('.runs a.row').length===1`);
  await evaluate(`history.back()`);await settled(`document.querySelectorAll('.runs a.row').length===4`);
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='*'&&localStorage.getItem('oberth.upstreams')==='*'`),'Back to the default view retained a saved subset');
  await client.loaded('/repos?view=all','.repos a.row');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===3`),'reloading the default view restored a subset');
 });
 await test('replay',async()=>{
  await ready('/runs','.runs a.row');
  const copied=await evaluate(`({page:location.pathname+location.search,links:Array.from(document.querySelectorAll('nav a')).map(link=>link.getAttribute('href')),run:document.querySelector('.runs a.row').getAttribute('href')})`);
  check(new URL(copied.page,'https://oberth.invalid').searchParams.get('upstreams')==='*','fresh All URL was not canonical');
  check([...copied.links,copied.run].every(path=>new URL(path,'https://oberth.invalid').searchParams.get('upstreams')==='*'),'All links omitted the effective selection');
  await evaluate(`chooseUpstreams(['mirror'])`);await settled(`document.querySelectorAll('.runs a.row').length===1`);
  await client.loaded('/repos?view=all','.repos a.row');
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='mirror'&&document.querySelectorAll('.repos a.row').length===1`),'unqualified entry did not resolve the saved choice');
  for(const path of [copied.page,...copied.links.filter(path=>/^\/(runs|repos|issues|status)\?/.test(path)),copied.run]) {
   await evaluate(`localStorage.setItem('oberth.upstreams','mirror')`);
   await client.loaded(path,path.startsWith('/runs/')?'.run-head .run-identity':path.startsWith('/runs?')?'.runs a.row':path.startsWith('/repos?')?'.repos a.row':path.startsWith('/issues')?'.issues a.row':'.server-facts');
   await settled(`document.querySelector('#upstream-toggle').getAttribute("aria-label")==='Upstreams: all'`);
   check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='*'&&localStorage.getItem('oberth.upstreams')==='*'&&Array.from(document.querySelectorAll('#upstream-options input')).every(input=>input.checked)`),'copied All link replayed a later saved subset '+path);
  }
  await ready('/runs?upstreams=origin,mirror,origin','.runs a.row');
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='mirror,origin'&&localStorage.getItem('oberth.upstreams')==='mirror,origin'`),'effective selection was not canonicalized');
 });
 await test('request_budget',async()=>{
  const measurements=[];
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   const originalBudgetFetch=window.fetch;window.budgetReads={issues:0,counts:0,runs:0,total:0};
   window.fetch=async(path,options)=>{
    const url=new URL(path,location.href);
    if(url.pathname.startsWith('/api/'))window.budgetReads.total++;
    if(url.pathname==='/api/runs')window.budgetReads.runs++;
    if(url.pathname==='/api/runs/counts')window.budgetReads.counts++;
    if(url.pathname!=='/api/issues')return originalBudgetFetch(path,options);
    window.budgetReads.issues++;
    const reply=await originalBudgetFetch(path,options),base=(await reply.json()).issues[0];
    const choice=url.searchParams.get('upstreams'),names=choice===null||choice==='*'?null:choice.split(','),working=new URLSearchParams(location.search).get('view')==='working';
    const all=Array.from({length:10000},(_,i)=>({...base,id:i+1,repo:(i%2?'mirror/tools/cli':'origin/team/api'),upstream:i%2?'mirror':'origin',state:i%3===0?'closed':'open',work_status:'',delivery:'none',run_live:false,last_worker:null,lock:working?{owner:'fixture-worker',expires_at:'2026-11-16T21:22:00Z'}:null})).reverse().filter(issue=>names===null||names.includes(issue.upstream));
    for(const issue of all)issue.view=(${fixtureIssueView.toString()})(issue);
    const selected=all.filter(issue=>(url.searchParams.get('state')==='all'||issue.state===(url.searchParams.get('state')||'open'))&&(!url.searchParams.get('work_status')||issue.work_status===url.searchParams.get('work_status')));
    const before=Number(url.searchParams.get('before')),offset=before?selected.filter(issue=>issue.id>=before).length:0,issues=selected.slice(offset,offset+Number(url.searchParams.get('limit')||50));
    return new Response(JSON.stringify({issues,counts:(${fixtureIssueCounts.toString()})(all,${fixtureIssueView.toString()}),total:selected.length,offset,next_before:offset+issues.length<selected.length?issues.at(-1).id:0,next_after:offset?issues[0].id:0}));
   };`});
  try {
   let allReads,allRequests,allNextRequests,allStatusRequests;
   for(const selection of ['*','origin','empty,mirror,origin','']) {
    await ready('/issues?upstreams='+encodeURIComponent(selection),'.pages .position');
    const counts=await evaluate(`({...window.budgetReads,rows:document.querySelectorAll('.issues a.row').length,position:document.querySelector('.pages .position').textContent})`);
    if(selection==='*'){allReads=counts.issues;allRequests=counts.total;}
    check(counts.issues===allReads&&counts.issues===1&&counts.total===allRequests,'10k issues used more requests than All '+JSON.stringify(counts));
    check(counts.rows===(selection===''?0:50),'10k issue fixture did not produce the expected page '+JSON.stringify(counts));
    let next=null;
    if(selection!=='') {
     await evaluate(`document.querySelector('.pages a').click()`);await settled(`document.querySelector('.pages .position')?.textContent.startsWith('51-')`);
     next=await evaluate(`window.budgetReads`);
     if(selection==='*')allNextRequests=next.total-counts.total;
     check(next.issues===2&&next.total-counts.total===allNextRequests,'next filtered issue page fetched history '+JSON.stringify({allRequests,next}));
    }
    await ready('/status?upstreams='+encodeURIComponent(selection),'.server-facts');
    await settled(`document.querySelectorAll('#upstream-options input').length===3`);
    const status=await evaluate(`window.budgetReads`);
    if(selection==='*')allStatusRequests=status.total;
    check(status.counts===3&&status.runs===0&&status.total===allStatusRequests,'server overview did not use bounded aggregate reads without run history');
    await ready('/issues?view=working&upstreams='+encodeURIComponent(selection),'.pages .position');
    const working=await evaluate(`({...window.budgetReads,rows:document.querySelectorAll('.issues a.row').length,position:document.querySelector('.pages .position').textContent})`);
    check(working.issues>=1&&working.issues<=2&&working.rows===(selection===''?0:50),'In progress must use at most two bounded issue reads '+JSON.stringify(working));
    measurements.push({selection,issuePage:counts,nextPage:next,status,working});
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
  await writeFile(client.artifacts+'/upstream-request-budget.json',JSON.stringify({issues:10000,measurements},null,2));
 });
 await test('none',async()=>{
  await ready('/runs?upstreams=','.runs .empty');
  check(await evaluate(`!document.querySelector('.runs a.row,.run-side .repo-toggle')`),'empty selection showed runs');
  await evaluate(`document.querySelector('#upstream-toggle').click();Array.from(document.querySelectorAll('#upstream-options button')).find(button=>button.textContent==='All').click()`);await settled(`document.querySelectorAll('.runs a.row').length===4`);
  await evaluate(`Array.from(document.querySelectorAll('#upstream-options button')).find(button=>button.textContent==='None').click()`);await settled(`!!document.querySelector('.runs .empty')`);
  await client.loaded('/repos?view=all','.repos .empty');
  check(await evaluate(`new URLSearchParams(location.search).has('upstreams')&&new URLSearchParams(location.search).get('upstreams')===''`),'empty selection did not persist across reload');
  await ready('/repos?view=all&upstreams=','.repos .empty');
  check(await evaluate(`!document.querySelector('.repos a.row')`),'empty selection showed repositories');
  await ready('/issues?upstreams=','.issues a.row');
  check(await evaluate(`(()=>{const rows=Array.from(document.querySelectorAll('.issues a.row'));return rows.length>0&&rows.every(row=>Number(row.dataset.key)%5===4&&row.querySelector('.place').textContent==='—'&&row.querySelector('.place').title==='—');})()`),'empty selection showed upstream issues');
  await ready('/status?upstreams=','.server-facts');
  check(await evaluate(`document.querySelector('.server-facts').textContent.includes('Repositories3, 3 upstreams')`),'empty picker changed the server overview');
 });
 await test('storage',async()=>{
  await ready('/runs','.runs a.row');
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`Storage.prototype.getItem=()=>{throw new Error('storage disabled')};Storage.prototype.setItem=()=>{throw new Error('storage disabled')};const authenticatedFetch=window.fetch;window.fetch=(path,options={})=>authenticatedFetch(path,{...options,headers:{...options.headers,Authorization:'Bearer '+${JSON.stringify(client.token)}}});`});
  try {
   await client.loaded('/runs?upstreams=mirror','.runs a.row');
   check(await evaluate(`document.querySelectorAll('.runs a.row').length===1&&document.querySelector('#upstream-toggle').getAttribute("aria-label")==='Upstreams: 1'`),'selection failed without local storage');
   await evaluate(`chooseUpstreams([])`);await settled(`!!document.querySelector('.runs .empty')`);
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}

 });
 await test('row_click',async()=>{
  // Real mouse clicks: the whole row toggles and the picker stays open (owner TG 1699).
  await ready('/runs','.runs a.row');
  await client.cdp('Page.bringToFront');
  const click=async selector=>{
   const {x,y}=await evaluate(`(()=>{const r=document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect();return {x:r.right-6,y:r.top+r.height/2};})()`);
   await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',x,y,button:'left',clickCount:1});
   await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',x,y,button:'left',clickCount:1});
  };
  await click('#upstream-toggle');
  check(await evaluate(`!document.querySelector('#upstream-options').hidden`),'mouse did not open the picker');
  const row=`Array.from(document.querySelectorAll('#upstream-options label')).find(label=>label.querySelector('input').dataset.key==='mirror')`;
  await evaluate(`${row}.id='row-mirror'`);
  await click('#row-mirror');
  await settled(`document.querySelectorAll('.runs a.row').length===3`);
  check(await evaluate(`!document.querySelector('#upstream-options').hidden`),'clicking a row closed the picker');
  check(await evaluate(`!document.querySelector('#upstream-options input[data-key="mirror"]').checked`),'clicking the row away from its checkbox did not toggle it');
  await evaluate(`Array.from(document.querySelectorAll('#upstream-options label')).find(label=>label.querySelector('input').dataset.key==='mirror').id='row-mirror'`);
  await click('#row-mirror');
  await settled(`document.querySelector('#upstream-options input[data-key="mirror"]').checked`);
  check(await evaluate(`!document.querySelector('#upstream-options').hidden`),'second row click closed the picker');
  await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',x:5,y:400,button:'left',clickCount:1});
  await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',x:5,y:400,button:'left',clickCount:1});
  check(await evaluate(`document.querySelector('#upstream-options').hidden`),'clicking outside did not close the picker');
 });
 await test('keyboard',async()=>{
  await ready('/runs','.runs a.row');
  await client.cdp('Page.bringToFront');
  await evaluate(`document.querySelector('#upstream-toggle').focus()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',text:'\r',unmodifiedText:'\r',windowsVirtualKeyCode:13});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  check(await evaluate(`document.querySelector('#upstream-toggle').getAttribute('aria-expanded')==='true'&&!document.querySelector('#upstream-options').hidden`),'keyboard did not open disclosure');
  await evaluate(`document.querySelector('#upstream-options input[data-key="mirror"]').focus()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',text:' ',unmodifiedText:' ',windowsVirtualKeyCode:32});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32});
  await settled(`document.querySelectorAll('.runs a.row').length===3`);
  check(await evaluate(`document.activeElement.dataset.key==='mirror'&&!document.activeElement.checked`),'checkbox focus lost on redraw');
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  check(await evaluate(`document.activeElement.id==='upstream-toggle'&&document.querySelector('#upstream-options').hidden&&document.querySelector('#upstream-toggle').getAttribute('aria-expanded')==='false'`),'Escape did not close and restore focus');
  await client.cdp('Accessibility.enable');
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  const tree=await client.cdp('Accessibility.getFullAXTree');
  check(tree.nodes.some(node=>node.role?.value==='button'&&node.name?.value==='Upstreams: 2')&&['empty 0','mirror 1','origin 2'].every(name=>tree.nodes.some(node=>node.role?.value==='checkbox'&&node.name?.value===name)),'selector missing accessible button or checkbox labels '+JSON.stringify(tree.nodes.filter(node=>['button','checkbox'].includes(node.role?.value)).map(node=>({role:node.role.value,name:node.name?.value}))));
  for(const width of [320,360,760,1024,1280]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await evaluate('new Promise(requestAnimationFrame)');
   check(await evaluate(`document.documentElement.scrollWidth<=${width}&&document.querySelector('#upstream-options').getBoundingClientRect().right<=${width}&&document.querySelector('#upstream-options').getBoundingClientRect().left>=0`),'upstream menu overflowed at '+width);
   check(await evaluate(`getComputedStyle(document.querySelector('#upstream-options')).position==='fixed'&&Array.from(document.querySelectorAll('#upstream-options label')).every(label=>label.getBoundingClientRect().height===document.querySelector('#upstream-options label').getBoundingClientRect().height)`),'dropdown lost its button-relative position or uniform rows at '+width);
   check(await evaluate(`Math.abs(document.querySelector('#upstream-options').getBoundingClientRect().top-document.querySelector('#upstream-toggle').getBoundingClientRect().bottom-4)<1`),'upstream menu detached from button at '+width);
   if(width===360||width===1280){const capture=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/upstreams-${width}.png`,Buffer.from(capture.data,'base64'));}
  }
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 });
 await test('long-names',async()=>{
  await ready('/repos?view=all&upstreams=*','.repos');await evaluate('screen.reading');
  await classicScrollbar(client,17);
  await evaluate(`upstreamNames=['engineering-europe-internal-mirror'];upstreamCounts=new Map([[upstreamNames[0],3]]);paintUpstreams();upstreamToggle.click()`);
  try {
   for(const width of [320,360,760,1024,1280])for(const palette of ['light','dark']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
    await evaluate('new Promise(requestAnimationFrame)');
    const menu=await evaluate(`(()=>{theme(${JSON.stringify(palette)});const r=upstreamOptions.getBoundingClientRect();return {left:r.left,right:r.right,client:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth};})()`);
    check(menu.left>=0&&menu.right<=menu.client&&menu.scroll<=menu.client,'long upstream names must keep the menu inside the usable viewport '+JSON.stringify({width,palette,menu}));
   }
  }finally{await client.cdp('Emulation.clearDeviceMetricsOverride');await ready('/runs?upstreams=*','.runs a.row');}
 });
 await evaluate(`localStorage.removeItem('oberth.upstreams')`);
 return results;
}
