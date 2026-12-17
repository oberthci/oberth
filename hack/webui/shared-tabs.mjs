import {classicScrollbar} from './narrow-viewport.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {tabLayout} from './tab-layout.mjs';
import {twoBoxes} from './two-boxes.mjs';

export async function sharedTabs(client,{baseline=process.argv.includes('--baseline')}={}) {
 if(!baseline)await twoBoxes(client);
 const source=workspaceInjection(workspaceFixture())+`
 const tabCountsFetch=fetch;
 window.fetch=async(path,options)=>{
  const response=await tabCountsFetch(path,options),url=new URL(path,location.href);
  if(url.pathname!=='/api/runs/counts'||url.searchParams.has('held'))return response;
  const counts=await response.json(),totals={queued:0,running:1,failed:0,passed:1166,cancelled:0};Object.assign(counts,totals);
  if(url.searchParams.get('by_repo')==='true')counts.repositories=counts.repositories.map((group,index)=>({...group,counts:index===0?totals:{}}));
  return new Response(JSON.stringify(counts));
 };`;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source}),results=[];
 try {
  for(const width of [900,1100,1150,1440,320,360,380,400,600,768,760,820,1340])for(const palette of ['dark','light']) {
   const pages=[];
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   for(const [page,path,label] of [['runs','/runs?view=all','Run views'],['repos','/repos?view=all','Repository views'],['issues','/issues?view=all','Issue views']]) {
    await client.loaded(path,'.lens-tabs');await client.evaluate('screen.reading');await classicScrollbar(client);await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const geometry=await client.evaluate(`(()=>{
     const pagePickerAbove=()=>{const picker=document.querySelector('.milestone-picker'),list=document.querySelector('.issues');return !picker||picker.checkVisibility()&&picker.getBoundingClientRect().bottom<=list.getBoundingClientRect().top;};
     const strip=document.querySelector('[aria-label=${JSON.stringify(label)}]'),panel=strip.closest('.list-panel'),allTabs=[...strip.querySelectorAll('.ltab')],tabs=allTabs.filter(n=>n.checkVisibility()),first=tabs[0],r=strip.getBoundingClientRect(),p=panel.getBoundingClientRect(),f=first.getBoundingClientRect(),s=getComputedStyle(first),side=document.querySelector('main aside.milestones'),list=document.querySelector('.runs,.repos,.issues'),sideBox=side?.getBoundingClientRect(),listBox=list.getBoundingClientRect();
     return {label:strip.getAttribute('aria-label'),left:r.left,top:r.top,scopeHeight:document.querySelector('.issue-scope')?.getBoundingClientRect().height||0,height:r.height,firstLeft:f.left,panelLeft:p.left,first:first.className,firstText:first.firstChild.textContent,allCount:strip.querySelector('.ltab.all b').textContent,
      panelWidth:strip.clientWidth,containerWidth:panel.clientWidth,moreWidth:strip.querySelector('.tab-more')?.checkVisibility()?strip.querySelector('.tab-more').getBoundingClientRect().width:null,shownCountVisibility:tabs.map(n=>n.querySelector('b').checkVisibility()),countVisibility:allTabs.map(n=>getComputedStyle(n.querySelector('b')).display!=='none'),archive:strip.querySelector('.archive-choice')?.checkVisibility(),filter:{visible:Boolean(side?.checkVisibility()),right:sideBox?.left>=listBox.right-1,below:sideBox?.top>=panel.getBoundingClientRect().bottom+15,width:sideBox?.width,sourceOrder:!side||Boolean(list.closest(".filter-results").compareDocumentPosition(side)&Node.DOCUMENT_POSITION_FOLLOWING),pickerAbove:pagePickerAbove()},scroll:strip.scrollWidth>strip.clientWidth,overflow:document.documentElement.scrollWidth>innerWidth,wrap:getComputedStyle(strip).flexWrap,
      style:{font:s.fontSize,padding:s.paddingInline,gap:s.gap,color:s.color,border:s.borderLeftWidth,active:s.boxShadow},
      fonts:tabs.map(n=>parseFloat(getComputedStyle(n).fontSize)),gaps:tabs.slice(1).map((n,i)=>n.getBoundingClientRect().left-tabs[i].getBoundingClientRect().right+parseFloat(getComputedStyle(n).paddingLeft)+parseFloat(getComputedStyle(tabs[i]).paddingRight)),padding:parseFloat(s.paddingLeft),stripGap:parseFloat(getComputedStyle(strip).columnGap),info:document.querySelectorAll('main .status-info').length,stripInfo:strip.querySelectorAll(':scope > .status-info').length,counts:allTabs.map(n=>n.querySelector('b')?.textContent),whole:tabs.every(n=>{const b=n.getBoundingClientRect();return b.left>=r.left-1&&b.right<=r.right+1&&n.scrollWidth<=n.clientWidth;}),
      rows:[...document.querySelectorAll('.runs a.row,.repos a.row,.issues a.row')].map(n=>({height:n.getBoundingClientRect().height,scroll:n.scrollWidth>n.clientWidth}))};
    })()`);
    if(!baseline){
     if(geometry.containerWidth>600)check(geometry.countVisibility.every(Boolean),'all tab counts must be visible at desktop widths '+JSON.stringify({page,width,palette,geometry}));
     if(geometry.containerWidth>600)check(geometry.shownCountVisibility.every(Boolean),'visible tabs must retain counts above 600px');
     if(width>=1100&&page!=='repos')check(geometry.filter.visible&&geometry.filter.right,'filter column must be on the right '+JSON.stringify({page,width,palette,geometry}));
     if(width>=1100&&page!=='repos')check(Math.abs(geometry.filter.width-(page==='issues'&&width>=1280&&width<1340?292:width<1340?264:404))<=1,'filter columns retain their widths');
     if(page!=='repos')check(geometry.filter.sourceOrder,'keyboard order must reach the list before its side panel');
     if(width<1100&&page!=='repos')check(geometry.filter.visible&&geometry.filter.below&&geometry.filter.pickerAbove,'narrow boxes must keep the list before its side panel');
     if(page==='repos'&&width>=380)check(geometry.archive,'Show archived must remain reachable above 360px '+JSON.stringify({width,palette,geometry}));
     check(geometry.moreWidth===null||geometry.moreWidth>=72,'More control must keep its full label '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.fonts.every(n=>n>=12)&&geometry.gaps.every(n=>n>=8)&&geometry.padding>=4,'tab labels need 12px text and a visible gap '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.info===1&&geometry.stripInfo===1,'one glossary button belongs on the strip');
     check(geometry.first.split(' ').includes('all')&&Math.abs(geometry.firstLeft-geometry.left)<=1&&Math.abs(geometry.left-geometry.panelLeft-1)<=1,'shared tabs must start with All at the left edge '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.height===(width<=760?44:43)&&!geometry.scroll&&!geometry.overflow&&geometry.wrap==='nowrap'&&geometry.whole&&geometry.rows.every(r=>r.height===37&&!r.scroll),'shared tab strip or row overflow '+JSON.stringify({page,width,palette,geometry}));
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
   if(!baseline&&width>=1100)check(pages.filter(p=>p.page!=='repos').every(p=>Math.abs(p.filter.width-pages[0].filter.width)<=1),'filter columns must have the same width');
   if(!baseline)check(pages.every(p=>Math.abs(p.left-pages[0].left)<=1&&Math.abs(p.top-p.scopeHeight-(pages[0].top-pages[0].scopeHeight))<=1&&p.height===pages[0].height&&JSON.stringify(p.style)===JSON.stringify({...pages[0].style,padding:p.containerWidth<=1000?'4px':'8px',gap:p.containerWidth<=1000?'4px':'6px'})),'primary tab strips must share position, height and style '+JSON.stringify({width,palette,pages}));
  }
  results.push({layout:await tabLayout(client,{baseline})});
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 if(!baseline){results.push({narrowRepos:await narrowRepositoryViews(client)});await detailTabsAndOverflow(client);}
 results.push({repoFilters:await repoFilters(client,{baseline})});
 return results;
}

// Repositories uses the same global upstream choice as the other lists.
export async function repoFilters(client,{baseline=false}={}) {
 const results=[];
 for(const width of [320,768,1440])for(const palette of ['dark','light']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  for(const [selection,count] of [['*',3],['origin',2],['mirror',1],['empty',0]]) {
   await client.loaded('/repos?view=all&upstreams='+selection,'.repos');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const geometry=await client.evaluate(`({rows:document.querySelectorAll('.repos a.row').length,side:!!document.querySelector('.repository-workspace aside'),scroll:document.documentElement.scrollWidth,query:new URLSearchParams(location.search).get('upstreams')})`);
   if(!baseline)check(geometry.rows===count&&!geometry.side&&geometry.scroll<=width&&geometry.query===selection,'one upstream filter must scope the full-width repo list '+JSON.stringify({width,palette,selection,geometry}));
   results.push({width,palette,selection,...geometry});
  }
 }
 await client.loaded('/repos?view=all&upstreams=*','.lens-tabs');await client.evaluate('screen.reading');
 return results;
}

async function detailTabsAndOverflow(client) {
 for(const width of [320,768,1440])for(const path of ['/issues/12154']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,'.lens-tabs');await client.evaluate('screen.reading');
  const geometry=await client.evaluate(`(()=>{const strip=document.querySelector('.lens-tabs'),tabs=[...strip.querySelectorAll('.ltab')];return {info:document.querySelectorAll('main .status-info').length,scroll:strip.scrollWidth>strip.clientWidth,fonts:tabs.map(n=>parseFloat(getComputedStyle(n).fontSize))};})()`);
  check(geometry.info===(path.startsWith('/issues')?0:1)&&!geometry.scroll&&geometry.fonts.every(n=>n>=12),'detail strip readability '+JSON.stringify({path,width,geometry}));
  if(path.startsWith('/issues'))continue;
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
 for(const width of [361,380,400,600])for(const palette of ['dark','light'])for(const view of ['all','attention','healthy']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/repos?view='+view,'.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
  const geometry=await client.evaluate(`(()=>{const strip=document.querySelector('.lens-tabs'),archive=strip.querySelector('.archive-choice'),r=strip.getBoundingClientRect();return {width:r.width,menu:!!strip.querySelector('.tab-more')?.checkVisibility(),menuWidth:strip.querySelector('.tab-more')?.getBoundingClientRect().width,scroll:strip.scrollWidth>strip.clientWidth,archive:archive.checkVisibility(),whole:archive.getBoundingClientRect().right<=r.right+1,pieces:[...strip.children].filter(n=>n.checkVisibility()).map(n=>({text:n.textContent.slice(0,20),width:n.getBoundingClientRect().width}))};})()`);
  check(geometry.archive&&geometry.whole&&!geometry.scroll&&(!geometry.menu||geometry.menuWidth>=72),'narrow repository views must keep archive reachable '+JSON.stringify({width,palette,view,geometry}));
  results.push({width,palette,view,...geometry});
  if(width===361&&palette==='dark'){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/archive-${view}-361-dark.png`,Buffer.from(shot.data,'base64'));}
 }
 return results;
}
