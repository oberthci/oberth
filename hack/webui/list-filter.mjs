import {writeFile} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {check,deadline} from './cdp.mjs';
import {themeContrast} from './theme-browser.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function listFilters(client) {
 const results=[];
 await filterAppearance(client);
 const settled=()=>deadline('filter response',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.filterPending&&!screen.reading)resolve();else requestAnimationFrame(test);};test();})`));
 const type=text=>client.evaluate(`(()=>{const input=screen.filterInput;input.focus();input.value=${JSON.stringify(text)};const start=performance.now();input.dispatchEvent(new Event('input',{bubbles:true}));const elapsed=performance.now()-start;const visible=[...main.querySelectorAll('.issues a.row,.runs a.row,.repos a.row')].filter(n=>n.checkVisibility()).map(n=>n.dataset.key);const expected=screen.listItems?.filter(item=>listMatches(item,location.pathname.slice(1),input.value)).map(item=>String(item.id));return {elapsed,rendered_ms:performance.now()-start,visible,expected};})()`);
 for(const width of [1440,390])for(const [kind,path,selector,query] of [
  ['issues','/issues?view=all','.issues a.row','flaky'],['runs','/runs?view=all','.runs a.row','22222222'],['repositories','/repos?view=all','.repos a.row','api']]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,selector);await settled();await client.evaluate('document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))');
  const layout=await client.evaluate(`(()=>{const input=screen.filterInput,bar=input.closest('.list-filter-bar'),tabs=bar.firstChild,a=input.getBoundingClientRect(),b=tabs.getBoundingClientRect();return {count:document.querySelectorAll('.list-filter input[type="search"]').length,milestoneSearch:document.querySelectorAll('.milestone-search').length,label:input.placeholder,inside:!!input.closest('.list-panel'),ownLine:a.top>=b.bottom,overflow:document.documentElement.scrollWidth>innerWidth,barHeight:bar.getBoundingClientRect().height,expectedHeight:parseFloat(getComputedStyle(bar).getPropertyValue('--bar')),headerSearch:!!document.querySelector('header input[type="search"]')};})()`);
  check(layout.count===1&&layout.milestoneSearch===(kind==='issues'?1:0)&&layout.label==='Filter '+kind&&layout.inside&&!layout.headerSearch&&!layout.overflow&&layout.ownLine===(width===390)&&(width===390||layout.barHeight===layout.expectedHeight),'filter placement '+JSON.stringify({kind,width,layout}));
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'/',text:'/'});
  check(await client.evaluate('document.activeElement===screen.filterInput'),'slash focus');
  const requestStart=client.requests.length;
  const immediate=await type(query);
  check(immediate.visible.length>0&&(!immediate.expected||JSON.stringify(immediate.visible)===JSON.stringify(immediate.expected)),'loaded rows filter synchronously '+JSON.stringify({kind,width,immediate}));
  await settled();
  const final=await client.evaluate(`({ids:[...main.querySelectorAll(${JSON.stringify(selector)})].map(n=>n.dataset.key),focus:document.activeElement===screen.filterInput,value:screen.filterInput.value,query:new URLSearchParams(location.search).get('query'),view:new URLSearchParams(location.search).get('view')})`);
  check(final.ids.length>0&&final.focus&&final.value===query&&final.query===query&&final.view==='all','filter changed view or focus '+JSON.stringify(final));
  const reads=client.requests.slice(requestStart).filter(r=>r.path.startsWith('/api/')&&!['/api/events/wait','/api/status'].includes(r.path));
  check(reads.length<=(kind==='repositories'?0:2),'typing request budget '+JSON.stringify(reads));
  // Read refreshes preserve the exact input node, selection and focus.
  const retained=await client.evaluate(`(async()=>{const input=screen.filterInput;input.setSelectionRange(1,2);await refresh(screen);return {same:input===screen.filterInput,focus:document.activeElement===input,start:input.selectionStart,end:input.selectionEnd,value:input.value};})()`);
  check(retained.same&&retained.focus&&retained.start===1&&retained.end===2&&retained.value===query,'refresh changed input '+JSON.stringify(retained));
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape'});await settled();
  check(await client.evaluate(`screen.filterInput.value===''&&!new URLSearchParams(location.search).has('query')&&document.activeElement===screen.filterInput`),'Escape did not clear');
  results.push({kind,width,layout,immediate,reads:reads.map(r=>r.path),retained});
 }
 // Text composes with repository scope and cursors without changing the view.
 await client.loaded('/issues?view=all&repo=origin/team/api','.issues a.row');await settled();await type('flaky');await settled();
 check(await client.evaluate(`screen.listItems.every(i=>i.repo==='origin/team/api')&&new URLSearchParams(location.search).get('repo')==='origin/team/api'`),'issue scope lost');
 await client.evaluate(`main.querySelector('.issue-filter[data-filter="repo"] a').click()`);await settled();
 check(await client.evaluate(`screen.filterInput.value==='flaky'&&new URLSearchParams(location.search).get('query')==='flaky'&&!new URLSearchParams(location.search).has('repo')`),'scope removal lost text');
 await client.loaded('/issues?view=all&query=%20','.issues a.row');await settled();
 await client.evaluate(`main.querySelector('.pages a[aria-keyshortcuts="ArrowRight"]').click()`);await settled();
 check(await client.evaluate(`screen.listData.page.offset===50&&screen.filterInput.value===' '&&new URLSearchParams(location.search).has('before')`),'paging lost text or order');
 await client.loaded('/issues?view=all','.issues a.row');await settled();await type('#12');await settled();
 check(await client.evaluate(`screen.listItems.length===0&&Number(main.querySelector('.ltab.closed b').textContent)===1&&new URLSearchParams(location.search).get('view')==='all'`),'empty chosen view hid Closed match');
 await client.evaluate(`main.querySelector('.ltab.closed').click()`);await settled();
 check(await client.evaluate(`screen.listItems[0].id===12&&screen.filterInput.value==='#12'`),'Closed match lost text');
 // A burst uses only one trailing list/count pair. All history, number and Closed counts survive.
 await client.loaded('/issues?view=all','.issues a.row');await settled();
 let start=client.requests.length;
 await client.evaluate(`for(let i=1;i<=10;i++){screen.filterInput.value='abcdefghij'.slice(0,i);screen.filterInput.dispatchEvent(new Event('input'));}`);await settled();
 check(client.requests.slice(start).filter(r=>r.path==='/api/issues').length<=2,'ten letters exceeded issue budget');
 await type('#1');await settled();
 check(await client.evaluate(`screen.listItems.some(i=>i.id===1)&&Number(document.querySelector('.ltab.closed b').textContent)>0&&new URLSearchParams(location.search).get('view')==='all'`),'number/history/Closed matches lost');
 await client.loaded('/runs?view=all','.runs a.row');await settled();start=client.requests.length;
 await client.evaluate(`for(let i=1;i<=10;i++){screen.filterInput.value='abcdefghij'.slice(0,i);screen.filterInput.dispatchEvent(new Event('input'));}`);await settled();
 check(client.requests.slice(start).filter(r=>['/api/runs','/api/runs/counts'].includes(r.path)).length<=2,'ten letters exceeded run budget');
 // Delay an old answer beyond a newer answer, including a transport that ignores cancellation.
 await client.loaded('/issues?view=all','.issues a.row');await settled();
 await client.evaluate(`window.filterFetch=fetch;window.oldFilterRelease=null;window.fetch=async(path,options)=>{const u=new URL(path,location.href);if(u.pathname==='/api/issues'&&u.searchParams.get('query')==='old-answer'){const response=await filterFetch(path,{...options,signal:undefined});await new Promise(r=>oldFilterRelease=r);return response;}return filterFetch(path,options);};`);
 await type('old-answer');await deadline('old request delayed',()=>client.evaluate(`new Promise(resolve=>{const test=()=>oldFilterRelease?resolve():requestAnimationFrame(test);test();})`));
 await type('flaky');await settled();
 const stale=await client.evaluate(`(async()=>{const before=main.textContent;oldFilterRelease();await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));return {same:before===main.textContent,value:screen.filterInput.value};})()`);
 check(stale.same&&stale.value==='flaky','stale response replaced a newer filter');
 await client.evaluate('window.fetch=filterFetch');
 // replaceState means a reload keeps text and Back returns to the preceding page.
 await client.loaded('/repos','.repos a.row');await client.evaluate(`navigate('/issues?view=all')`);await settled();await type('flaky');await settled();
 await client.evaluate(`history.back()`);await deadline('filter back',()=>client.evaluate(`new Promise(resolve=>{const test=()=>location.pathname==='/repos'&&document.querySelector('.repos')?resolve():requestAnimationFrame(test);test();})`));
 await client.loaded('/issues?view=all&query=flaky&milestones=','.issues a.row');await settled();
 check(await client.evaluate(`screen.filterInput.value==='flaky'&&screen.listItems.every(i=>/flaky/i.test(i.title))`),'reload lost filter');
 for(const [path,selector] of [['/status','.server-facts'],['/issues/42','.issue h1'],['/runs/22222222','.run-identity']]){await client.loaded(path,selector);check(await client.evaluate(`!document.querySelector('.list-filter,header input[type="search"]')`),'detail/status has search '+path);}
 // Existing multiple milestone selections are one server scope, including a non-All view.
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())});
 for(const view of ['all','working']) {
  await client.loaded('/issues?view='+view+'&milestones=102,103','.issues a.row');await settled();
  await client.evaluate('window.scopeReads=[];const previousScopeFetch=fetch;window.fetch=(path,options)=>{if(new URL(path,location.href).pathname==="/api/issues")scopeReads.push(String(path));return previousScopeFetch(path,options);};');
  await type('hybrid');await settled();
  const scoped=await client.evaluate('({reads:scopeReads,ids:screen.listItems.map(i=>i.id),view:new URLSearchParams(location.search).get("view"),scopes:new URLSearchParams(location.search).get("milestones")})');
  check(scoped.reads.length>0&&scoped.reads.length<=2&&scoped.ids.length>0&&scoped.view===view&&scoped.scopes==='102,103'&&scoped.reads.every(path=>new URL(path,'http://fixture.invalid').searchParams.get('milestones')==='102,103'),'combined milestone query budget '+JSON.stringify(scoped));
 }
 await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 await writeFile(client.artifacts+'/list-filter.json' ,JSON.stringify({results,stale},null,2));
 return results;
}

export async function filterAppearance(client) {
 const results=[];
 for(const width of [1280,320,1440,360])for(const palette of ['light','dark'])for(const [page,path] of [
  ['runs','/runs?view=all'],['repos','/repos?view=all'],['issues','/issues?view=all'],['milestones','/issues?kind=milestone&view=all'],['milestone-sidebar','/issues?view=all']]) {
  const sidebar=page==='milestone-sidebar';
  const inputSelector=sidebar?'.milestone-search':'.list-filter input';
  const barSelector=sidebar?'.milestone-title':'.list-filter-bar';
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,inputSelector);await client.evaluate('screen.reading');
  await client.evaluate(`theme(${JSON.stringify(palette)});document.activeElement?.blur();document.fonts.ready.then(()=>document.querySelector('${barSelector}').scrollIntoView({block:'nearest'}))`);
  const appearance=()=>client.evaluate(`(()=>{
   const input=document.querySelector('${inputSelector}'),bar=input.closest('${barSelector}'),tabs=bar.querySelector('.lens-tabs'),kbd=bar.querySelector('kbd'),style=getComputedStyle(input),probe=document.createElement('span');
   probe.style.color='var(--edge)';bar.append(probe);const controlEdge=getComputedStyle(probe).color;probe.remove();
   return {border:style.borderTopColor,borderWidth:style.borderTopWidth,hintBorder:kbd&&getComputedStyle(kbd).borderTopColor,expectedBorder:getComputedStyle(bar).borderBottomColor,controlEdge,background:style.backgroundColor,bar:getComputedStyle(bar).backgroundColor,tabs:tabs&&getComputedStyle(tabs).backgroundColor,
    hint:!!kbd?.checkVisibility(),focus:input.matches(':focus-visible'),outline:style.outlineStyle,outlineWidth:style.outlineWidth,
    overflow:document.documentElement.scrollWidth>innerWidth,count:document.querySelectorAll('${inputSelector}').length};
  })()`);
  const rest=await appearance();
  check((sidebar||rest.bar===rest.tabs)&&(rest.background==='rgba(0, 0, 0, 0)'||rest.background===rest.bar),'filter background must match its bar '+JSON.stringify({page,width,palette,rest}));
  check(rest.count===1&&rest.hint===!sidebar&&!rest.focus&&!rest.overflow,'filter at rest '+JSON.stringify({page,width,palette,rest}));
  check(rest.border===rest.controlEdge&&(sidebar||rest.hintBorder===rest.expectedBorder)&&rest.borderWidth==='1px','filter uses the shared accessible control edge '+JSON.stringify({page,width,palette,rest}));
  const contrast=await themeContrast(client);
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
  await writeFile(`${client.artifacts}/filter-${page}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
  if(sidebar)await client.evaluate(`document.querySelector('${inputSelector}').focus({preventScroll:true})`);
  else await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'/',text:'/'});
  const focus=await appearance();
  check(focus.focus&&focus.outline==='solid'&&focus.outlineWidth==='2px'&&!focus.hint&&focus.background===rest.background,'filter focus must retain its background and ring '+JSON.stringify({page,width,palette,focus}));
  const focusedContrast=await themeContrast(client);
  if(page==='runs'&&width===1280)await filterFocusContrastControl(client);
  const focusedShot=await client.cdp('Page.captureScreenshot',{format:'png'});
  await writeFile(`${client.artifacts}/filter-${page}-${width}-${palette}-focus.png`,Buffer.from(focusedShot.data,'base64'));
  results.push({page,width,palette,rest,focus,contrast,focusedContrast});
 }
 await writeFile(client.artifacts+'/filter-appearance.json',JSON.stringify(results,null,2));
 return results;
}

async function filterFocusContrastControl(client) {
 await client.evaluate(`window.filterContrastSheet=new CSSStyleSheet();filterContrastSheet.replaceSync('.list-filter input:focus-visible { outline-color: color-mix(in srgb, var(--accent) 1%, transparent) !important; }');document.adoptedStyleSheets=[...document.adoptedStyleSheets,filterContrastSheet]`);
 try {
  await assert.rejects(()=>themeContrast(client),/theme contrast below its minimum/,'translucent filter focus ring must fail contrast');
 } finally {
  await client.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==filterContrastSheet);delete window.filterContrastSheet');
 }
 await themeContrast(client);
}
