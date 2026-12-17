import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {writeFile} from 'node:fs/promises';
import {tableAlignment} from './table-alignment.mjs';

export async function designPass(client) {
 const results=[];
 results.push({tableAlignment:await tableAlignment(client)});
 await repositoryChipFeedback(client);
 for(const width of [1280,390]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  const gate=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`let releaseRead;const readGate=new Promise(r=>releaseRead=r),originalRead=fetch;window.fetch=async(...a)=>{await readGate;return originalRead(...a)};`});
  try {
   await client.loaded('/issues','.list-filter input');
   const before=await client.evaluate(`({y:document.querySelector('.list-filter input').getBoundingClientRect().top,pending:document.documentElement.hasAttribute('data-ui-auth-pending'),hidden:getComputedStyle(document.querySelector('header')).visibility==='hidden',focus:[...document.querySelectorAll('header a,header button')].every(n=>{n.focus();return document.activeElement!==n}),blank:[...document.querySelectorAll('select')].some(n=>n.checkVisibility()&&!n.options.length)})`);
   check(before.pending&&before.hidden&&before.focus,'stored-token shell reserves space without usable pending controls');
   check(!before.blank,'initial phone filters have known options or remain hidden');
   await client.evaluate('releaseRead();screen.reading');
   const after=await client.evaluate(`({y:document.querySelector('.list-filter input').getBoundingClientRect().top,pending:document.documentElement.hasAttribute('data-ui-auth-pending')})`);
   check(before.y===after.y&&!after.pending,'scope and auth arrival must not move the usable filter '+JSON.stringify({width,before,after}));
   results.push({width,before,after});
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:gate.identifier});}
  await classicScrollbar(client,17);
  await client.evaluate(`upstreamNames=['J','regional-release-notification-service'];upstreamCounts=new Map(upstreamNames.map(n=>[n,12]));paintUpstreams();document.querySelector('#upstream-toggle').click()`);
  const popup=await client.evaluate(`(()=>{const p=document.querySelector('#upstream-options'),b=p.getBoundingClientRect();return {left:b.left,right:b.right,width:innerWidth,usable:document.documentElement.clientWidth,rows:[...p.querySelectorAll('label')].map(n=>({height:n.getBoundingClientRect().height,title:n.title,accessible:n.getAttribute('aria-label'),span:n.lastChild.title,text:n.textContent}))}})()`);
  check(popup.left>=8&&popup.right<=popup.usable-8&&popup.rows.every(r=>r.height===36&&r.title===r.text&&r.accessible===r.text&&r.span===r.text),'upstream choices stay whole-height and viewport-contained '+JSON.stringify(popup));
  await client.evaluate(`upstreamCounts.set('J',33);paintUpstreams()`);
  check(await client.evaluate(`document.querySelector('#upstream-options label').title==='J 33'&&document.querySelector('#upstream-options label').getAttribute('aria-label')==='J 33'`),'upstream count refresh updates full titles and names');
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  check(await client.evaluate(`document.querySelector('#upstream-options').hidden&&document.activeElement===document.querySelector('#upstream-toggle')`),'Escape closes upstreams and returns focus');
  await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1});
  check(await client.evaluate(`matchMedia('(pointer:coarse)').matches&&[...document.querySelectorAll('.list-filter input,.milestone-picker,.tab-more,.milestone-search')].every(n=>parseFloat(getComputedStyle(n).fontSize)>=16)&&document.querySelector('.list-filter input').enterKeyHint==='search'`),'touch-editable filters must use 16px and search metadata');
  await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:false});
  for(const reduce of ['no-preference','reduce']) {
   await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-reduced-motion',value:reduce}]});
   const feedback=await client.evaluate(`(()=>{const b=document.querySelector('#signout');b.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,button:0,isPrimary:true}));const s=getComputedStyle(b);b.getAnimations().forEach(a=>a.finish());const pressed={marked:b.hasAttribute('data-pointer-pressed'),transform:s.transform,opacity:s.opacity,duration:s.transitionDuration,property:s.transitionProperty};document.dispatchEvent(new PointerEvent('pointercancel',{bubbles:true}));const released=!b.hasAttribute('data-pointer-pressed')&&getComputedStyle(b).transitionDuration.split(',').every(t=>parseFloat(t)===0);b.dispatchEvent(new KeyboardEvent('keydown',{bubbles:true,key:' '}));const keyboard=!b.hasAttribute('data-pointer-pressed');return {pressed,released,keyboard}})()`);
   check(feedback.pressed.marked&&feedback.released&&feedback.keyboard&&feedback.pressed.duration.split(',').every(t=>parseFloat(t)===.16),'only pointer press uses the shared feedback duration '+JSON.stringify(feedback));
   if(reduce==='no-preference')check(feedback.pressed.transform.startsWith('matrix(0.97'),'pointer press reaches the shared scale');
   results.push({width,reduce,feedback});
   if(reduce==='reduce')check(feedback.pressed.transform==='none','reduced motion drops press movement');
   for(const selector of ['#theme','#upstream-toggle','.status-info','.ltab'])check(await client.evaluate(`(()=>{const n=document.querySelector(${JSON.stringify(selector)});if(!n)return true;n.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,button:0,isPrimary:true}));return !n.hasAttribute('data-pointer-pressed')})()`),'frequent controls stay instant '+selector);
  }
  check(await client.evaluate(`(()=>{theme('dark');const dark=document.querySelector('meta[name=theme-color]').content;theme('light');return dark==='#191a21'&&document.querySelector('meta[name=theme-color]').content==='#282a36'&&document.querySelector('meta[name=viewport]').content.includes('viewport-fit=cover')&&!document.querySelector('meta[name=viewport]').content.includes('maximum-scale')})()`),'browser chrome follows explicit themes and keeps zoom available');
  const runGate=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`let releaseRun;const runGate=new Promise(r=>releaseRun=r),runFetch=fetch;window.fetch=async(...a)=>{await runGate;return runFetch(...a)};`});
  try {
   await client.loaded('/runs/22222222abcdef','.run-head');
   const before=await client.evaluate(`({height:document.querySelector('.run-head').getBoundingClientRect().height,top:document.querySelector('.run-workspace').getBoundingClientRect().top})`);
   await client.evaluate('releaseRun();screen.reading');
   const after=await client.evaluate(`document.querySelector('.run-workspace').getBoundingClientRect().top`);
   check(before.height===58&&before.top===after,'run heading reserves its final geometry '+JSON.stringify({width,before,after}));
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:runGate.identifier});}
  await classicScrollbar(client,17);
  await client.evaluate(`document.querySelector('.steps .secret')?.closest('.row').click()`);
  const steps=await client.evaluate(`(()=>{fitStepRail();return [...document.querySelectorAll('.steps .row')].map(r=>({height:r.getBoundingClientRect().height,right:r.getBoundingClientRect().right-parseFloat(getComputedStyle(r).paddingRight),label:r.querySelector('.step-label').getBoundingClientRect().right,badge:r.querySelector('.secret')?.getBoundingClientRect().right,font:parseFloat(getComputedStyle(r.querySelector('.step-name')).fontSize)}))})()`);
  check(steps.every(r=>r.height===36&&r.label<=r.right&&(!r.badge||r.badge<=r.right)&&r.font>=11),'whole rail names and badges fit at required widths '+JSON.stringify({width,steps}));
  results.push({width,popup,steps});
 }
 await client.cdp('Emulation.clearDeviceMetricsOverride');
 await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-reduced-motion',value:'reduce'}]});
 await writeFile(client.artifacts+'/design-pass.json',JSON.stringify(results,null,2));
 return results;
}

export async function repositoryChipFeedback(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:390,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs?view=all&upstreams=*','.run-side [data-repo]');await client.evaluate('screen.reading');
 await client.evaluate(`document.querySelector('.run-side [data-repo]').click()`);await client.evaluate('screen.reading');
 const pointer=await client.evaluate(`(()=>{const r=document.querySelector('.repo-chip').getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
 await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',...pointer,button:'left',buttons:1,clickCount:1});
 const instant=await client.evaluate(`(()=>{const n=document.querySelector('.repo-chip');return n.checkVisibility()&&!n.hasAttribute('data-pointer-pressed')&&getComputedStyle(n).transform==='none'&&!n.getAnimations().length})()`);
 await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',...pointer,button:'left',buttons:0,clickCount:1});await client.evaluate('screen.reading');
 check(instant&&await client.evaluate(`!new URLSearchParams(location.search).has('repos')`),'repository filter removal remains instant and keeps its click action');
}
