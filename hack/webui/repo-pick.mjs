import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

const selectedStyle = `row => {
 const style=getComputedStyle(row),name=getComputedStyle(row.querySelector('.ms-name')||row),probe=document.createElement('span');
 const context=document.createElement('canvas').getContext('2d'),rgb=colour=>{context.fillStyle=colour;context.fillRect(0,0,1,1);return [...context.getImageData(0,0,1,1).data].slice(0,3);};
 const luminance=colour=>rgb(colour).reduce((sum,c,i)=>{c/=255;return sum+(c<=.04045?c/12.92:((c+.055)/1.055)**2.4)*[.2126,.7152,.0722][i];},0);
 const contrast=(a,b)=>(Math.max(luminance(a),luminance(b))+.05)/(Math.min(luminance(a),luminance(b))+.05);
 row.append(probe);probe.style.backgroundColor='var(--selected)';const full=rgb(getComputedStyle(probe).backgroundColor);
 probe.style.backgroundColor='var(--accent)';const accent=getComputedStyle(probe).backgroundColor;probe.remove();
 const panel=getComputedStyle(row.closest('aside')).backgroundColor,surface=rgb(panel);
 return {background:style.backgroundColor,bar:style.backgroundImage,barSize:style.backgroundSize,origin:style.backgroundOrigin,divider:style.borderBottomColor,color:style.color,weight:style.fontWeight,nameWeight:name.fontWeight,shadow:style.boxShadow,
  halfTint:rgb(style.backgroundColor).every((n,i)=>Math.abs(n-(full[i]+surface[i])/2)<=1),tintContrast:contrast(style.backgroundColor,panel),textContrast:contrast(style.color,style.backgroundColor),barContrast:contrast(accent,style.backgroundColor)};
}`;
const inventory = `() => [...main.querySelectorAll('aside [role="button"], aside button, aside a[aria-current], .repo-side [aria-current]')].filter(row=>!row.matches('.repo-reset'))`;

export async function repoPick(client) {
 const results=[];
 for(const palette of ['light','dark']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:1000,deviceScaleFactor:1,mobile:false});
  const fixture=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())});
  await client.loaded('/issues','.milestones .ms-row');await client.evaluate('screen.reading');
  await client.evaluate(`theme(${JSON.stringify(palette)});main.querySelector('.milestones .ms-row').click()`);await client.evaluate('screen.reading');
  const reference=await client.evaluate(`(()=>{
   const row=main.querySelector('.milestones .ms-row[aria-current="true"]');
   return {style:(${selectedStyle})(row),outline:getComputedStyle(row).outlineStyle,accent:getComputedStyle(row).getPropertyValue('--accent').trim(),selected:row.checkVisibility()};
  })()`);
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:fixture.identifier});
  check(reference.selected&&reference.outline==='none'&&reference.style.bar.startsWith('linear-gradient(')&&reference.style.barSize==='3px 100%, auto'&&reference.style.origin==='border-box, border-box'&&reference.style.divider==='rgba(0, 0, 0, 0)'&&reference.style.halfTint&&reference.style.weight==='700'&&reference.style.nameWeight==='700','Milestones selected row needs half tint, 3px left bar and bold text '+JSON.stringify(reference));
  // Repositories has no side panel; Status's Server parts are facts, not choices.
  // Freeze this inventory so future selectable rows must join the comparison.
  const pages=[];
  for(const [path,ready] of [['/repos','.repos a.row'],['/status','.setting-row']]) {
   await client.loaded(path,ready);await client.evaluate('screen.reading');
   const facts=await client.evaluate(`({selectable:(${inventory})().length,selected:[...main.querySelectorAll('aside [aria-current="true"],aside [aria-pressed="true"]')].map(${selectedStyle}),sides:main.querySelectorAll('aside').length})`);
   check(facts.selectable===0&&!facts.selected.length&&facts.sides===(path==='/status'?1:0),'side-panel selection inventory changed; compare new choices with Milestones '+JSON.stringify({path,facts}));
   pages.push({path,...facts});
  }
  for(const width of [320,600,760,768,1280]) {
   const issueFixture=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())});
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?milestone=101','.milestones .ms-row[aria-current="true"]');await client.evaluate('screen.reading');
   const milestone=await client.evaluate(`(()=>{const row=main.querySelector('.milestones .ms-row[aria-current="true"]');return {style:(${selectedStyle})(row),visible:row.checkVisibility(),height:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth};})()`);
   check(milestone.visible&&milestone.height===37&&!milestone.overflow&&JSON.stringify(milestone.style)===JSON.stringify(reference.style),'Milestones selection must retain shared style at every viewport '+JSON.stringify({width,palette,milestone,reference}));
   const issueShot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(client.artifacts+'/milestone-pick-'+width+'-'+palette+'.png',Buffer.from(issueShot.data,'base64'));
   await tabTo(client,'.milestones .ms-row[aria-current="true"]');await selectedFocus(client);
   await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:issueFixture.identifier});
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs?view=all&upstreams=*','.runs a.row');await client.evaluate('screen.reading');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const mark=client.events.length;
   const before=await client.evaluate(`(()=>{
    window.pickNodes={view:screen,rows:main.querySelector('.runs'),side:main.querySelector('.run-side'),bar:main.querySelector('.list-filter-bar'),history:history.length,replace:history.replaceState,push:history.pushState,replaces:0,pushes:0};
    history.replaceState=function(...args){pickNodes.replaces++;return pickNodes.replace.apply(this,args);};
    history.pushState=function(...args){pickNodes.pushes++;return pickNodes.push.apply(this,args);};
    return {history:history.length,repos:[...pickNodes.side.querySelectorAll('[data-repo]')].map(row=>row.dataset.repo),counts:[...pickNodes.side.querySelectorAll('.ms-count')].map(row=>row.textContent),pressed:pickNodes.side.querySelectorAll('[aria-pressed="true"]').length};
   })()`);
   check(before.repos.length>=2&&before.pressed===0,'unselected repository rows must not be pressed');
   const toggle=async repo=>{await client.evaluate(`main.querySelector('[data-repo="${repo}"]').click()`);await client.evaluate('screen.reading');};
   const facts=()=>client.evaluate(`(()=>{
    const side=main.querySelector('.run-side'),selected=[...side.querySelectorAll('[aria-pressed="true"]')],unselected=[...side.querySelectorAll('[aria-pressed="false"]')];
    return {same:pickNodes.view===screen&&pickNodes.rows===main.querySelector('.runs')&&pickNodes.side===side&&pickNodes.bar===main.querySelector('.list-filter-bar'),history:history.length,replaces:pickNodes.replaces,pushes:pickNodes.pushes,
     url:location.pathname+location.search,selected:selected.map(row=>({repo:row.dataset.repo,style:(${selectedStyle})(row)})),
     plain:unselected.every(row=>(getComputedStyle(row).outlineStyle==='none'||row.matches(':focus-visible'))&&getComputedStyle(row).backgroundColor!==${JSON.stringify(reference.style.background)}&&getComputedStyle(row).backgroundImage==='none'&&getComputedStyle(row).fontWeight!=='700'&&getComputedStyle(row,'::before').content==='none'),
     counts:[...side.querySelectorAll('.ms-count')].map(row=>row.textContent),repos:screen.listItems.map(run=>run.repo),rowHeights:[...side.querySelectorAll('[data-repo]')].map(row=>row.getBoundingClientRect().height),
     block:selected.length===2&&selected[0].nextElementSibling===selected[1]&&Math.abs(selected[0].getBoundingClientRect().bottom-selected[1].getBoundingClientRect().top)<.01&&selected.every(row=>getComputedStyle(row).borderBottomColor==='rgba(0, 0, 0, 0)'&&(getComputedStyle(row).outlineStyle==='none'||row.matches(':focus-visible'))),
     visible:selected.some(row=>row.checkVisibility())||[...main.querySelectorAll('.repo-chip')].some(row=>row.checkVisibility()),overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   await toggle(before.repos[0]);const one=await facts();
   check(one.same&&one.history===before.history&&one.replaces===1&&one.pushes===0,'repository toggle must replace history and retain page nodes '+JSON.stringify(one));
   check(one.selected.length===1&&one.selected[0].repo===before.repos[0]&&one.repos.length&&one.repos.every(repo=>repo===before.repos[0]),'repository toggle must update the run list '+JSON.stringify(one));
   check(one.visible&&!one.overflow&&one.plain&&one.selected.every(row=>JSON.stringify(row.style)===JSON.stringify(reference.style)&&row.style.halfTint&&row.style.barContrast>=3&&row.style.textContrast>=4.5),'repository selected style differs from Milestones or lacks contrast '+JSON.stringify({width,palette,one,reference}));
   check(JSON.stringify(one.counts)===JSON.stringify(before.counts)&&one.rowHeights.every(height=>height===0||height===37),'repository rows or run counts changed '+JSON.stringify(one));
   await toggle(before.repos[1]);const two=await facts();
   check(two.same&&two.selected.length===2,'second repository toggles in place');
   check(two.block&&two.selected.every(row=>JSON.stringify(row.style)===JSON.stringify(reference.style)),'adjacent selected rows must form one calm block without double borders '+JSON.stringify(two));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(client.artifacts+'/repo-pick-'+width+'-'+palette+'.png',Buffer.from(shot.data,'base64'));
   await toggle(before.repos[0]);const removed=await facts();
   check(removed.same&&removed.selected.length===1&&removed.selected[0].repo===before.repos[1],'repository toggles off in place');
   await client.evaluate(`main.querySelector('.repo-reset').click()`);await client.evaluate('screen.reading');const reset=await facts();
   check(reset.same&&!reset.selected.length&&reset.plain&&!new URL(reset.url,client.origin).searchParams.has('repos')&&reset.replaces===4&&!reset.pushes,'Reset must clear selection in place '+JSON.stringify(reset));
   {
    // Real Tab traversal reaches rows; native keys exercise both activation paths.
    await tabTo(client,'.repo-toggle');
    await key(client,' ',32);await client.evaluate('screen.reading');
    check((await facts()).selected.length===1,'Space must select repository row');
    await selectedFocus(client);
    await key(client,'Enter',13);await client.evaluate('screen.reading');
    check((await facts()).selected.length===0,'Enter must clear repository row');
   }
   const loads=client.events.slice(mark).filter(event=>event.method==='Page.loadEventFired'||event.method==='Page.frameNavigated'||event.method==='Network.requestWillBeSent'&&event.params.type==='Document');
   check(!loads.length,'repository toggles caused navigation or a load event');
   await toggle(before.repos[0]);const saved=await facts();
   await client.evaluate(`history.replaceState=pickNodes.replace;history.pushState=pickNodes.push`);
   // A selected view survives actual reload, view links, Back, and a Repositories link.
   await client.loaded(saved.url,'.runs a.row');await client.evaluate('screen.reading');
   check(await client.evaluate(`main.querySelector('[aria-pressed="true"]').dataset.repo===${JSON.stringify(before.repos[0])}`),'reload lost repository choice');
   await client.evaluate(`main.querySelector('.ltab.passed').click()`);await client.evaluate('screen.reading');
   check(await client.evaluate(`new URLSearchParams(location.search).get('repos')===${JSON.stringify(before.repos[0])}`),'view link lost repository choice');
   await client.evaluate(`history.back()`);
   await client.evaluate(`new Promise(resolve=>{const test=()=>{if(new URLSearchParams(location.search).get('view')==='all'&&main.querySelector('.ltab.all[aria-current="page"]'))resolve();else requestAnimationFrame(test);};test();})`);
   await client.evaluate('screen.reading');
   check(await client.evaluate(`main.querySelector('[aria-pressed="true"]').dataset.repo===${JSON.stringify(before.repos[0])}`),'Back lost repository choice');
   results.push({width,palette,reference,milestone,pages,one,two,removed,reset,loads:loads.length});
  }
 }
 await client.loaded('/repos','.repos a.row');await client.evaluate('screen.reading');
 const repo=await client.evaluate(`main.querySelector('.repos a.row').dataset.key`);
 await client.evaluate(`main.querySelector('.repos a.row').click()`);await client.evaluate('screen.reading');
 check(await client.evaluate(`main.querySelector('.repo-toggle[aria-pressed="true"]').dataset.repo===${JSON.stringify(repo)}`),'Repositories link lost repository choice');
 await writeFile(client.artifacts+'/repo-pick.json',JSON.stringify(results,null,2)+'\n');
 return results;
}
async function tabTo(client,selector) {
 await client.evaluate(`main.querySelector('.list-filter input').focus()`);
 for(let i=0;i<20;i++) {
  await key(client,'Tab',9);
  if(await client.evaluate(`document.activeElement.matches(${JSON.stringify(selector)})`))return;
 }
 check(false,'Tab must reach '+selector);
}
async function selectedFocus(client) {
 const focus=await client.evaluate(`(()=>{const row=document.activeElement,style=getComputedStyle(row);return {selected:row.getAttribute('aria-current'),visible:row.matches(':focus-visible'),outline:style.outlineStyle,width:style.outlineWidth};})()`);
 check(focus.selected==='true'&&focus.visible&&focus.outline==='solid'&&focus.width==='2px','selected row must retain keyboard focus indicator '+JSON.stringify(focus));
}
async function key(client,key,code) {
 for(const type of ['keyDown','keyUp'])await client.cdp('Input.dispatchKeyEvent',{type,key,code:key===' '?'Space':key,windowsVirtualKeyCode:code});
}
