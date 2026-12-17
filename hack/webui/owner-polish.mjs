import {writeFile,mkdir} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {themeContrast} from './theme-browser.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

// Owner review #2576. Use the same invented wire fixtures before and after.
export async function ownerPolish(client,{baseline=false,only=0,shots=client.artifacts}={}) {
 const results=[],phase=baseline?'before':'after';
 await mkdir(shots,{recursive:true});
 const fixture=workspaceFixture();
 for(const [index,status] of [[3,'review'],[5,'waiting'],[8,'']])Object.assign(fixture.issues[index],{lock:null,delivery:'none',work_status:status});
 const source=workspaceInjection(fixture)+`
 const ownerFetch=fetch;window.fetch=async(path,options)=>{
  const response=await ownerFetch(path,options),url=new URL(path,location.href);
  if(url.pathname==='/api/runs/counts'&&!url.searchParams.has('held')){
   const page=await response.json();page.queued=0;page.running=0;page.passed=3;
   for(const group of page.repositories||[]){group.counts.queued=0;group.counts.running=0;if(!group.counts.failed)group.counts.passed=1;}
   return new Response(JSON.stringify(page));
  }
  if(url.pathname==='/api/runs'&&url.searchParams.get('view')==='running')return new Response(JSON.stringify({runs:[],total:0}));
  if(url.pathname==='/api/runs'){
   const page=await response.json(),now=Date.parse('2026-11-16T20:22:00Z');
   page.runs=page.runs.map((run,i)=>({...run,status:run.status==='failed'?'failed':'passed',display_reason:run.status==='failed'?run.display_reason:'',
    started_at:new Date(now-[3960,23100,68340,86400][i%4]*1000).toISOString(),
    finished_at:new Date(now-([3960,23100,68340,86400][i%4]-[1973,307,3720,48][i%4])*1000).toISOString()}));
   return new Response(JSON.stringify(page));
  }
  return response;
 };`;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source});
 const assert=(item,ok,message)=>{results.push({item,ok,message});if(!baseline&&(!only||item===only))check(ok,'owner item '+item+': '+message);};
 const shot=async name=>{const picture=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:false});await writeFile(shots+'/'+name+'.png',Buffer.from(picture.data,'base64'));};
 try {
  for(const width of [320,390,1100,1440])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1050,deviceScaleFactor:1,mobile:false});
   const tops=[];
   for(const [page,path] of [['runs','/runs?view=all&upstreams=*'],['repos','/repos?view=all&upstreams=*'],['issues','/issues?view=all&upstreams=*']]) {
    await client.loaded(path,'.list-filter input');await client.evaluate('screen.reading');
    await client.evaluate(`theme(${JSON.stringify(palette)});document.activeElement?.blur();document.fonts.ready`);
    await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
    const geometry=await client.evaluate(`(()=>{
     const box=n=>{const r=n.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:r.width,height:r.height};};
     const input=document.querySelector('.list-filter input'),side=document.querySelector('.milestone-search');
     const appearance=n=>{const s=getComputedStyle(n);return [s.backgroundColor,s.height,s.borderRadius,s.border,s.fontSize,s.fontWeight,s.paddingLeft,getComputedStyle(n,'::placeholder').color];};
     const tabs=[...document.querySelectorAll('.runs-workspace .ltab')],priorities=[...document.querySelectorAll('.priority-toggle')];
     const table=document.querySelector('.runs,.repos,.issues');
     return {top:box(document.querySelector('.list-panel')).top-box(document.querySelector('header')).bottom,
      overflow:document.documentElement.scrollWidth>innerWidth,rows:[...table.querySelectorAll('a.row')].map(n=>box(n).height),
      scope:!!document.querySelector('.issue-scope:empty'),tabs:tabs.map(n=>({tag:n.tagName,disabled:n.getAttribute('aria-disabled'),...box(n)})),
      messageHeader:document.querySelector('.runs .head > :last-child')?box(document.querySelector('.runs .head > :last-child')):null,
      times:[...document.querySelectorAll('.runs a.row .when')].map(n=>({time:box(n.querySelector('time')),duration:n.querySelector('.duration')?box(n.querySelector('.duration')):null,message:n.nextElementSibling?box(n.nextElementSibling):null,cell:box(n)})),
      history:[...document.querySelectorAll('.repos a.row')].map(n=>{const recent=n.querySelector('.recent');return {recent:box(recent),before:box(recent.previousElementSibling),after:box(recent.nextElementSibling),visible:recent.previousElementSibling.checkVisibility()&&recent.nextElementSibling.checkVisibility(),bars:[...recent.children].map(b=>box(b))};}),
      priorities:priorities.map(n=>({...box(n),visible:n.checkVisibility(),height:n.clientHeight,pressed:n.getAttribute('aria-pressed'),underline:getComputedStyle(n).boxShadow})),
      search:side?{left:appearance(input),right:appearance(side),placeholder:side.placeholder,hints:document.querySelectorAll('kbd').length}:null,
      progress:[...document.querySelectorAll('.done-bar')].map(n=>({...box(n),segments:n.children.length})),
      columns:document.querySelector('.milestones:not(.run-side) .ms-row')?.children.length};
    })()`);
    tops.push(geometry.top);
    if(!baseline&&(!only||only===7))results.push({item:7,page,width,palette,contrast:await themeContrast(client)});
    assert(4,!geometry.scope,page+' has no empty scope element');
    check(baseline||!geometry.overflow&&geometry.rows.every(h=>h===37),'owner one-line rows '+JSON.stringify({page,width,palette,geometry}));
    if(page==='runs') {
     assert(1,geometry.tabs.every(t=>t.tag==='A'&&!t.disabled),'zero-count run tabs are links');
     if(width===1440){
      const target=geometry.tabs[1];
      await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',x:(target.left+target.right)/2,y:(target.top+target.bottom)/2});
      assert(1,await client.evaluate(`getComputedStyle(document.querySelector('.ltab.running')).backgroundColor===getComputedStyle(document.querySelector('.ltab[aria-current=page]')).backgroundColor`),'hover uses the same tab fill');
      await shot(`${phase}-runs-hover-${width}-${palette}`);
      await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',x:0,y:0});
     }
     assert(1,geometry.tabs.slice(1).every((t,i)=>!t.width||!geometry.tabs[i].width||Math.abs(t.left-geometry.tabs[i].right)<1),'run tabs have no stripe between them');
     if(width>=1100){
      const times=geometry.times.filter(t=>t.duration);
      assert(2,times.length>1&&times.every(t=>Math.abs(t.duration.right-times[0].duration.right)<1&&Math.abs(t.duration.left-times[0].duration.left)<1),'elapsed times use an aligned track');
      assert(2,times.every(t=>t.message.left-t.cell.right>=20&&Math.abs(t.message.left-geometry.messageHeader.left)<1),'Message has breathing room and its header aligns');
     }
    }
    if(page==='repos'&&width>=1100)assert(3,geometry.history.every(h=>!h.visible||h.recent.left-h.before.right>=20&&h.after.left-h.recent.right>=20),'Last runs has space on both sides');
    if(page==='issues') {
     const visible=geometry.priorities.filter(p=>p.visible);
     if(visible.length)assert(5,visible.length===3&&visible.slice(1).every((p,i)=>p.left-visible[i].right>=4)&&visible.every(p=>p.height===28),'priority choices are separate, compact, one line');
     assert(6,JSON.stringify(geometry.search.left)===JSON.stringify(geometry.search.right)&&geometry.search.placeholder==='Filter milestones'&&geometry.search.hints===1,'all searches share one design and only the shortcut target has a hint');
     assert(7,geometry.progress.length>0&&geometry.progress.every(p=>p.height===(palette==='light'?8:4)),'milestone progress is legible');
     if(!baseline)check(geometry.columns===2,'one milestone progress column');
    }
    if([390,1440].includes(width))await shot(`${phase}-${page}-${width}-${palette}`);
    if(!baseline&&[320,390,1440].includes(width)) {
     await shot(`2504-${page}-${width}-${palette}-rest`);
     await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'/',text:'/'});
     await shot(`2504-${page}-${width}-${palette}-focus`);
     await client.evaluate('document.activeElement.blur()');
     if(page==='issues'){
      await client.evaluate(`document.querySelector('aside.milestones').scrollIntoView({block:'center'})`);
      await shot(`2503-milestones-${width}-${palette}`);
      await shot(`2504-milestones-${width}-${palette}-rest`);
      await client.evaluate(`document.querySelector('.milestone-search').focus()`);
      await shot(`2504-milestones-${width}-${palette}-focus`);
     }
    }
    if(page==='runs'&&!baseline&&(!only||only===1)) {
     // Folded menus retain the zero-count view on narrow screens, too.
     await client.evaluate(`navigate(document.querySelector('.ltab.running').getAttribute('href'))`);await client.evaluate('screen.reading');
     assert(1,await client.evaluate(`new URLSearchParams(location.search).get('view')==='running'&&!document.querySelector('.runs a.row')&&document.querySelectorAll('.runs .empty p').length===1`),'zero tab opens a one-line empty list');
     if([390,1440].includes(width))await shot(`${phase}-runs-empty-${width}-${palette}`);
    }
   }
   assert(4,tops.every(top=>Math.abs(top-tops[0])<1),'runs, repos and issues cards start at the same height');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}
