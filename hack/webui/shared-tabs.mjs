import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {tabLayout} from './tab-layout.mjs';

export async function sharedTabs(client,{baseline=process.argv.includes('--baseline')}={}) {
 const source=workspaceInjection(workspaceFixture())+`
 const tabCountsFetch=fetch;
 window.fetch=async(path,options)=>{
  const response=await tabCountsFetch(path,options),url=new URL(path,location.href);
  if(url.pathname!=='/api/runs/counts'||url.searchParams.has('held'))return response;
  const counts=await response.json();Object.assign(counts,{queued:0,running:1,failed:0,passed:1166,cancelled:0});
  return new Response(JSON.stringify(counts));
 };`;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source}),results=[];
 try {
  for(const width of [900,1100,1150,1440,320,360,380,400,600,768,760,820,1340])for(const palette of ['dark','light','mono','color']) {
   const pages=[];
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   for(const [page,path,label] of [['runs','/runs?view=all','Run views'],['repos','/repos?view=all','Repository views'],['issues','/issues?view=all','Issue views']]) {
    await client.loaded(path,'.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const geometry=await client.evaluate(`(()=>{
     const strip=document.querySelector('[aria-label=${JSON.stringify(label)}]'),panel=strip.closest('.list-panel'),allTabs=[...strip.querySelectorAll('.ltab')],tabs=allTabs.filter(n=>n.checkVisibility()),first=tabs[0],r=strip.getBoundingClientRect(),p=panel.getBoundingClientRect(),f=first.getBoundingClientRect(),s=getComputedStyle(first),side=document.querySelector('main aside.milestones'),list=document.querySelector('.runs,.repos,.issues'),sideBox=side.getBoundingClientRect(),listBox=list.getBoundingClientRect();
     return {label:strip.getAttribute('aria-label'),left:r.left,top:r.top,height:r.height,firstLeft:f.left,panelLeft:p.left,first:first.className,firstText:first.firstChild.textContent,allCount:strip.querySelector('.ltab.all b').textContent,
      panelWidth:strip.clientWidth,shownCountVisibility:tabs.map(n=>n.querySelector('b').checkVisibility()),countVisibility:allTabs.map(n=>n.querySelector('b').checkVisibility()),archive:strip.querySelector('.archive-choice')?.checkVisibility(),filter:{visible:side.checkVisibility(),left:sideBox.right<=listBox.left+1,width:sideBox.width},scroll:strip.scrollWidth>strip.clientWidth,overflow:document.documentElement.scrollWidth>innerWidth,wrap:getComputedStyle(strip).flexWrap,
      style:{font:s.fontSize,padding:s.paddingInline,gap:s.gap,color:s.color,border:s.borderLeftWidth,active:s.boxShadow},
      fonts:tabs.map(n=>parseFloat(getComputedStyle(n).fontSize)),gaps:tabs.slice(1).map((n,i)=>n.getBoundingClientRect().left-tabs[i].getBoundingClientRect().right+parseFloat(getComputedStyle(n).paddingLeft)+parseFloat(getComputedStyle(tabs[i]).paddingRight)),padding:parseFloat(s.paddingLeft),stripGap:parseFloat(getComputedStyle(strip).columnGap),info:document.querySelectorAll('main .status-info').length,stripInfo:strip.querySelectorAll(':scope > .status-info').length,counts:allTabs.map(n=>n.querySelector('b')?.textContent),whole:tabs.every(n=>{const b=n.getBoundingClientRect();return b.left>=r.left-1&&b.right<=r.right+1&&n.scrollWidth<=n.clientWidth;}),
      rows:[...document.querySelectorAll('.runs a.row,.repos a.row,.issues a.row')].map(n=>({height:n.getBoundingClientRect().height,scroll:n.scrollWidth>n.clientWidth}))};
    })()`);
    if(!baseline){
     if([900,1100,1150].includes(width))check(geometry.countVisibility.every(Boolean),'all tab counts must be visible at desktop widths '+JSON.stringify({page,width,palette,geometry}));
     if(geometry.panelWidth>600)check(geometry.shownCountVisibility.every(Boolean),'visible tabs must retain counts above 600px');
     if(width>=1100)check(geometry.filter.visible&&geometry.filter.left,'filter column must be on the left '+JSON.stringify({page,width,palette,geometry}));
     if(page==='repos'&&width>=380)check(geometry.archive,'Show archived must remain reachable above 360px '+JSON.stringify({width,palette,geometry}));
     check(geometry.fonts.every(n=>n>=12)&&geometry.gaps.every(n=>n>=8)&&geometry.padding>=4,'tab labels need 12px text and a visible gap '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.info===1&&geometry.stripInfo===1,'one glossary button belongs on the strip');
     check(geometry.first.split(' ').includes('all')&&Math.abs(geometry.firstLeft-geometry.left)<=1&&Math.abs(geometry.left-geometry.panelLeft-1)<=1,'shared tabs must start with All at the left edge '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.height===44&&!geometry.scroll&&!geometry.overflow&&geometry.wrap==='nowrap'&&geometry.whole&&geometry.rows.every(r=>r.height===37&&!r.scroll),'shared tab strip or row overflow '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.counts.every(n=>/^\d+$/.test(n))&&(page!=='runs'||geometry.allCount==='1167'),'shared tab counts must be plain digits '+JSON.stringify(geometry));
    }
    if(!baseline&&width===320&&palette==='dark') {
     await client.evaluate(`document.querySelector('.lens-tabs > .status-info').click();void 0`);
     const descriptions=await client.evaluate(`[...document.querySelectorAll('.status-legend:popover-open .legend-entry > span')].map(n=>({text:n.textContent,height:n.getBoundingClientRect().height}))`);
     check(descriptions.length===geometry.counts.length&&descriptions.every(n=>n.text&&n.height<=36),'glossary descriptions must fit two lines '+JSON.stringify({page,descriptions}));
     await client.evaluate(`document.querySelector('.lens-tabs > .status-info').blur();activeStatusTip?.hidePopover();void 0`);
    }
    if([1440,1150,1100,900,768,600,400,380,360,320].includes(width)&&['dark','light'].includes(palette)){
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/G-${page}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
    }
    if(!baseline&&page==='repos'&&[380,400,600].includes(width)&&palette==='dark') {
     await client.evaluate(`document.querySelector('.archive-choice input').click();void 0`);await client.evaluate('screen.reading');
     check(await client.evaluate(`new URLSearchParams(location.search).get('archived')==='include'&&document.querySelector('.archive-choice input').checked&&new URLSearchParams(location.search).get('upstreams')==='*'`),'narrow archive toggle must work without changing navbar scope');
    }
    pages.push({page,...geometry});results.push({page,width,palette,...geometry});
   }
   if(!baseline&&width>=1100)check(pages.every(p=>Math.abs(p.filter.width-pages[0].filter.width)<=1),'filter columns must have the same width');
   if(!baseline)check(pages.every(p=>Math.abs(p.left-pages[0].left)<=1&&Math.abs(p.top-pages[0].top)<=1&&p.height===pages[0].height&&JSON.stringify(p.style)===JSON.stringify(pages[0].style)),'primary tab strips must share position, height and style '+JSON.stringify({width,palette,pages}));
  }
  results.push({layout:await tabLayout(client,{baseline})});
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 if(!baseline){results.push({narrowRepos:await narrowRepositoryViews(client)});await detailTabsAndOverflow(client);}
 results.push({repoFilters:await repoFilters(client,{baseline})});
 return results;
}

// The local repository filter must never write the navbar's upstream scope.
export async function repoFilters(client,{baseline=false}={}) {
 const results=[];
 const inspect=()=>client.evaluate(`(()=>{
  const side=document.querySelector('aside[aria-label="Upstreams"]'),list=document.querySelector('.repos'),s=side.getBoundingClientRect(),r=list.getBoundingClientRect();
  return {global:new URLSearchParams(location.search).get('upstreams'),saved:localStorage.getItem('oberth.upstreams'),navbar:document.querySelector('#upstream-toggle').textContent,
   local:new URLSearchParams(location.search).get('upstream'),allCount:document.querySelector('.ltab.all b').textContent,rows:[...list.querySelectorAll('a.row')].map(n=>n.dataset.key),reset:!!side.querySelector('.repo-reset'),left:s.right<=r.left+1,
   options:[...side.querySelectorAll('.ms-row')].map(n=>({name:n.querySelector('.ms-name').textContent,count:n.querySelector('.ms-count').textContent,pressed:n.getAttribute('aria-pressed'),dim:getComputedStyle(n).opacity,height:n.getBoundingClientRect().height,scroll:n.scrollWidth>n.clientWidth}))};
 })()`);
 const click=async name=>{await client.evaluate(`[...document.querySelectorAll('aside[aria-label="Upstreams"] .ms-row')].find(n=>n.querySelector('.ms-name').textContent===${JSON.stringify(name)}).click();void 0`);await client.evaluate('screen.reading');};
 const shot=async label=>{const capture=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/${label}.png`,Buffer.from(capture.data,'base64'));};
 for(const width of [320,768,1440])for(const palette of ['dark','light']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/repos?view=all&upstreams=*','.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
  await shot(`H-all-${width}-${palette}`);
  await click('origin');const single=await inspect();await shot(`H-single-${width}-${palette}`);
  await click('mirror');const multiple=await inspect();
  if(!baseline){
   check(single.allCount==='2'&&single.rows.length===2&&single.rows.every(n=>n.startsWith('origin/')),'repo upstream filter must narrow only the list');
   check(multiple.local==='origin,mirror'&&multiple.allCount==='3'&&multiple.rows.length===3&&multiple.reset,'repo upstream filter must combine selected upstreams '+JSON.stringify({single,multiple}));
   check(multiple.options.every(n=>/^\d+$/.test(n.count)&&n.height===37&&!n.scroll&&(n.name==='empty'?n.dim==='0.45'&&n.pressed==='false':n.dim==='1'&&n.pressed==='true')),'repo filter counts, rows or dimming wrong '+JSON.stringify(multiple));
   check([single,multiple].every(n=>n.global==='*'&&n.saved==='*'&&n.navbar==='Upstreams: all'),'local filter changed the navbar upstream');
   if(width>=1100)check(multiple.left,'Upstreams filter must sit left of the repo list');
  }
  await shot(`H-selected-${width}-${palette}`);
  await click('origin');const remaining=await inspect();
  if(!baseline)check(remaining.local==='mirror'&&remaining.allCount==='1'&&remaining.rows.length===1&&remaining.rows[0].startsWith('mirror/'),'repo filter must toggle one selection off');
  if(remaining.reset)await client.evaluate(`document.querySelector('aside[aria-label="Upstreams"] .repo-reset').click();void 0`);
  else await client.loaded('/repos?view=all&upstreams=*','.lens-tabs');
  await client.evaluate('screen.reading');const reset=await inspect();
  if(!baseline)check(!reset.local&&!reset.reset&&reset.rows.length===3&&reset.options.every(n=>n.dim==='1'&&n.pressed==='true')&&reset.global==='*'&&reset.saved==='*','repo filter Reset must restore all locally');
  await shot(`H-reset-${width}-${palette}`);results.push({width,palette,single,multiple,remaining,reset});
 }
 if(!baseline){
  await client.loaded('/repos?view=all&archived=include&upstreams=origin,mirror','.lens-tabs');await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('[data-upstream="origin"]').dispatchEvent(new KeyboardEvent('keydown',{key:' ',bubbles:true}));void 0`);await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('[data-upstream="mirror"]').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));void 0`);await client.evaluate('screen.reading');
  const scoped=await inspect();
  check(scoped.global==='mirror,origin'&&scoped.saved==='mirror,origin'&&scoped.navbar==='Upstreams: 2'&&scoped.rows.length===3&&scoped.local==='origin,mirror','keyboard multi-select changed the navbar scope '+JSON.stringify(scoped));
  await client.evaluate(`document.querySelector('.ltab.healthy').click();void 0`);await client.evaluate('screen.reading');
  check(await client.evaluate(`new URLSearchParams(location.search).get('upstream')==='origin,mirror'&&new URLSearchParams(location.search).get('archived')==='include'&&document.querySelectorAll('.repos a.row').length===1`),'tab change lost local upstream or archive filter');
  await client.evaluate(`document.querySelector('aside[aria-label="Upstreams"] .repo-reset').click();void 0`);await client.evaluate('screen.reading');
  check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='healthy'&&new URLSearchParams(location.search).get('archived')==='include'&&new URLSearchParams(location.search).get('upstreams')==='mirror,origin'`),'Reset changed another filter');
  await client.loaded('/repos?view=all&upstream=empty&upstreams=*','.lens-tabs');await client.evaluate('screen.reading');
  check((await inspect()).rows.length===0,'zero-count upstream should be selectable');
  // Exercise an actual four-digit sidebar count without rendering a thousand list rows.
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`const largeRepoFetch=fetch;window.fetch=async(path,options)=>{const response=await largeRepoFetch(path,options);if(new URL(path,location.href).pathname!=='/api/repos')return response;const page=await response.json();page.repositories=Array.from({length:1001},(_,i)=>({...page.repositories[0],repo:'origin/team/repo'+i}));return new Response(JSON.stringify(page));};`});
  try {await client.loaded('/repos?view=all&upstream=empty&upstreams=*','.lens-tabs');await client.evaluate('screen.reading');check(await client.evaluate(`document.querySelector('[data-upstream="origin"] .ms-count').textContent==='1001'`),'repo filter counts must use plain digits');}
  finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await client.loaded('/repos?view=all&upstreams=*','.lens-tabs');await client.evaluate('screen.reading');
 return results;
}

async function detailTabsAndOverflow(client) {
 for(const width of [320,768,1440])for(const path of ['/issues/12154','/runs/'+'2'.repeat(32)]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,'.lens-tabs');await client.evaluate('screen.reading');
  const geometry=await client.evaluate(`(()=>{const strip=document.querySelector('.lens-tabs'),tabs=[...strip.querySelectorAll('.ltab')];return {info:document.querySelectorAll('main .status-info').length,scroll:strip.scrollWidth>strip.clientWidth,fonts:tabs.map(n=>parseFloat(getComputedStyle(n).fontSize))};})()`);
  check(geometry.info===1&&!geometry.scroll&&geometry.fonts.every(n=>n>=12),'detail strip readability '+JSON.stringify({path,width,geometry}));
  await client.evaluate(`document.querySelector('.lens-tabs > .status-info').click();void 0`);
  check(await client.evaluate(`document.querySelector('.status-legend:popover-open .legend-entry')!==null`),'one strip control must open its glossary');
  if(width===320){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/'+(path.startsWith('/issues')?'issue':'run')+'-glossary-320.png',Buffer.from(shot.data,'base64'));}
 }
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:1000,deviceScaleFactor:1,mobile:false});
 for(const [path,key] of [['/issues?view=all&milestone=102','working'],['/runs?view=all','held']]) {
  await client.loaded(path,'.tab-more');await client.evaluate('screen.reading');
  await client.evaluate(`(()=>{const more=document.querySelector('.tab-more');more.value=[...more.options].find(n=>new URL(n.value||'/',location.href).searchParams.get('view')===${JSON.stringify(key)}).value;more.dispatchEvent(new Event('change',{bubbles:true}));})()`);await client.evaluate('screen.reading');
  check(await client.evaluate(`new URLSearchParams(location.search).get('view')===${JSON.stringify(key)}&&document.querySelector('.ltab[aria-current=page]').checkVisibility()`),'More must navigate to its selected view');
  if(path.includes('milestone'))check(await client.evaluate(`new URLSearchParams(location.search).get('milestone')==='102'`),'More lost milestone scope');
 }
}

async function narrowRepositoryViews(client) {
 const results=[];
 for(const width of [361,380,400,600])for(const palette of ['dark','light','mono','color'])for(const view of ['all','attention','healthy']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/repos?view='+view,'.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
  const geometry=await client.evaluate(`(()=>{const strip=document.querySelector('.lens-tabs'),archive=strip.querySelector('.archive-choice'),r=strip.getBoundingClientRect();return {width:r.width,menu:!!strip.querySelector('.tab-more')?.checkVisibility(),menuWidth:strip.querySelector('.tab-more')?.getBoundingClientRect().width,scroll:strip.scrollWidth>strip.clientWidth,archive:archive.checkVisibility(),whole:archive.getBoundingClientRect().right<=r.right+1,pieces:[...strip.children].filter(n=>n.checkVisibility()).map(n=>({text:n.textContent.slice(0,20),width:n.getBoundingClientRect().width}))};})()`);
  check(geometry.archive&&geometry.whole&&!geometry.scroll&&(!geometry.menu||geometry.menuWidth>=72),'narrow repository views must keep archive reachable '+JSON.stringify({width,palette,view,geometry}));
  results.push({width,palette,view,...geometry});
  if(width===361&&palette==='mono'){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/archive-${view}-361-mono.png`,Buffer.from(shot.data,'base64'));}
 }
 return results;
}
