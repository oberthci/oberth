import {classicScrollbar} from './narrow-viewport.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function tabLayout(client,{baseline=false}={}) {
 const fixture=workspaceFixture(),results=[];
 fixture.issues=Array.from({length:60},(_,i)=>({...fixture.issues[i%fixture.issues.length],id:20000+i}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:'{'+workspaceInjection(fixture)+`
 const layoutFetch=fetch;window.fetch=async(path,options)=>{
  const response=await layoutFetch(path,options);
  if(new URL(path,location.href).pathname!=='/api/runs')return response;
  const data=await response.json();
  if(data.runs?.length)data.runs=Array.from({length:60},(_,i)=>({...data.runs[i%data.runs.length],id:i.toString(16).padStart(32,'0')}));
  return new Response(JSON.stringify(data));
 };}`});
 const settle=()=>client.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
 const shot=async name=>{const capture=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/${name}.png`,Buffer.from(capture.data,'base64'));};
 const inspect=(palette)=>client.evaluate(`${palette ? "theme("+JSON.stringify(palette)+");" : ""}(()=>{
     const strip=document.querySelector('.lens-tabs'),tabs=[...strip.querySelectorAll('.ltab')],more=strip.querySelector('.tab-more'),r=strip.getBoundingClientRect();
     const actual={more:!!more?.checkVisibility(),visible:tabs.filter(n=>n.checkVisibility()).length,choices:more?more.options.length-1:0,scroll:strip.scrollWidth>strip.clientWidth};
     // Probe the actual full labels and rendered controls, independently of the folding rule.
     const saved=[...strip.children].map(n=>[n,n.getAttribute('style')]);
     for(const tab of tabs)tab.style.setProperty('display','inline-flex','important');
     if(more)more.style.setProperty('display','none','important');
     const agents=strip.querySelector('.tab-agents');if(agents){agents.style.setProperty('position','static','important');agents.style.setProperty('flex','none','important');}
     const children=[...strip.children].filter(n=>n.checkVisibility()),boxes=children.map(n=>n.getBoundingClientRect());
     const fits=strip.scrollWidth<=strip.clientWidth&&children.every((n,i)=>boxes[i].left>=r.left-.5&&boxes[i].right<=r.right+.5&&n.scrollWidth<=n.clientWidth)&&boxes.slice(1).every((b,i)=>b.left>=boxes[i].right-.5);
     for(const [node,style] of saved){node.style.cssText=style||'';if(style===null)node.removeAttribute('style');}
     const pieces=[...strip.children].filter(n=>n.checkVisibility()).map(n=>{const b=n.getBoundingClientRect();return {class:n.className,left:b.left,right:b.right,scroll:n.scrollWidth,client:n.clientWidth};});
     const whole=pieces.every(n=>n.left>=r.left-.5&&n.right<=r.right+.5&&n.scroll<=n.client);
     return {...actual,fits,whole,pieces,total:tabs.length,probe:children.map((n,i)=>({text:n.textContent.slice(0,20),left:boxes[i].left,right:boxes[i].right})),archive:!!strip.querySelector('.archive-choice')?.checkVisibility(),titleLink:!!document.querySelector('.run-side .ms-title a'),title:document.querySelector('.run-side .ms-title')?.firstChild.textContent};
    })()`);
 try {
  // Header spacing belongs to the shared header, including the two typographic themes.
  for(const width of [320,400,768,1100,1299,1300,1301,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all','.lens-tabs');await client.evaluate('screen.reading');await classicScrollbar(client);
   for(const palette of ['auto','dark','light','mono','color']) {
    await client.evaluate(`theme(${JSON.stringify(palette)})`);await settle();
    const nav=await client.evaluate(`(()=>{
     const node=document.querySelector('header nav'),links=[...node.querySelectorAll('a')],boxes=links.map(n=>n.getBoundingClientRect()),text=links.map(n=>{const r=document.createRange();r.selectNodeContents(n);return r.getBoundingClientRect();});
     return {gutter:innerWidth-document.documentElement.clientWidth,gap:parseFloat(getComputedStyle(node).columnGap),padding:links.map(n=>[parseFloat(getComputedStyle(n).paddingLeft),parseFloat(getComputedStyle(n).paddingRight)]),gaps:boxes.slice(1).map((r,i)=>r.left-boxes[i].right),textGaps:text.slice(1).map((r,i)=>r.left-text[i].right),whole:boxes.every(r=>r.left>=0&&r.right<=document.documentElement.clientWidth)};
    })()`);
    const padding=width<1000?5:width<1300?8:10;
    if(!baseline)check(nav.gutter===15&&nav.whole&&nav.gap===2&&nav.padding.every(p=>p.every(n=>n===padding))&&nav.gaps.every(n=>Math.abs(n-2)<=.5)&&nav.textGaps.every(n=>n>=2*padding+1),'header nav must keep shared spacing in every theme '+JSON.stringify({width,palette,nav}));
    results.push({headerNav:true,width,palette,...nav});await shot(`R6-nav-${width}-${palette}`);
   }
  }
  for(const page of ['repos','runs','issues'])for(const palette of ['dark','light']) {
   await client.loaded('/'+page+'?view=all','.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   for(const width of [...new Set([360,380,600,700,1100,1440,...Array.from({length:26},(_,i)=>320+i*20)])]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});await settle();
    const geometry=await inspect();
    if(!baseline){
     check(!geometry.fits||!geometry.more&&geometry.visible===geometry.total,'tabs that fit must not fold into More '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.fits||geometry.more&&geometry.choices===geometry.total,'overflow must retain every tab in More '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.whole&&!geometry.scroll,'measured tab layout must keep controls whole '+JSON.stringify({page,width,palette,geometry}));
     if(page==='issues')check(geometry.total===8&&geometry.choices===8,'Open and all workspace views stay available');
     if(page==='repos')check(geometry.archive===(width>360),'only the rendered archive control consumes space');
     if(page==='runs')check(geometry.title==='Repositories'&&!geometry.titleLink,'Runs filter title must be plain text');
    }
    results.push({page,width,palette,...geometry});
    if([360,380,600,700,1100,1440].includes(width))await shot(`R4-tabs-${page}-${width}-${palette}`);
    if([1100,1440].includes(width)&&page!=='repos') {
     const alignment=await client.evaluate(`(()=>{const side=document.querySelector('aside.milestones');return {scroll:scrollY,top:side.getBoundingClientRect().top,title:side.querySelector('.ms-title').getBoundingClientRect().top,head:document.querySelector('.filter-results .row.head').getBoundingClientRect().top};})()`);
     if(!baseline)check(alignment.scroll===0&&Math.abs(alignment.title-alignment.head)<=1,'filter title must align with the list header at rest '+JSON.stringify({page,width,palette,alignment}));
     results.push({page,width,palette,alignment});await shot(`R6-rest-${page}-${width}-${palette}`);
    }
    if(width>=1100&&page!=='repos') {
     const before=await client.evaluate(`document.querySelector('aside.milestones').getBoundingClientRect().top`);
     await client.evaluate('scrollTo(0,500)');await settle();
     const sticky=await client.evaluate(`(()=>{const side=document.querySelector('aside.milestones'),list=document.querySelector('.filter-results'),r=side.getBoundingClientRect(),body=document.querySelector('.filter-body').getBoundingClientRect(),header=document.querySelector('header').getBoundingClientRect(),title=side.querySelector('.ms-title').getBoundingClientRect(),style=getComputedStyle(side),cover=document.elementFromPoint(r.left+r.width/2,header.bottom+2);return {position:style.position,top:r.top,bottom:r.bottom,headerBottom:header.bottom,padding:parseFloat(style.paddingTop),contentTop:title.top,covered:side.contains(cover),background:style.backgroundColor,bodyBottom:body.bottom,listTop:list.getBoundingClientRect().top,scroll:scrollY,rows:list.querySelectorAll('a.row').length};})()`);
     if(!baseline)check(sticky.rows>=50&&sticky.scroll===500&&before>100&&sticky.position==='sticky'&&Math.abs(sticky.top-48)<=1&&sticky.listTop<0&&sticky.bottom<=sticky.bodyBottom+1,'filter must stick while the long list scrolls '+JSON.stringify({page,width,palette,before,sticky}));
     if(!baseline)check(sticky.top<=sticky.headerBottom&&sticky.headerBottom-sticky.top<=1&&Math.abs(sticky.contentTop-sticky.top)<=1&&sticky.covered&&sticky.background!=='rgba(0, 0, 0, 0)','sticky filter title must meet the header without a gap '+JSON.stringify({page,width,palette,sticky}));
     await shot(`R5-sticky-${page}-${width}-${palette}`);results.push({page,width,palette,sticky});
     await client.evaluate('scrollTo(0,0)');await settle();
    }
   }
  }
  // Fit synchronously with a real theme change: no read or resize can repair stale state.
  for(const page of ['issues','runs','repos'])for(const width of [460,1100,368,370,470,474,476]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
   await client.loaded('/'+page+'?view=all','.lens-tabs');await client.evaluate('screen.reading');
   const painted=await inspect();
   if(!baseline)check(painted.fits===!painted.more,'paint must refit tabs '+JSON.stringify({page,width,painted}));
   await client.evaluate('theme("dark");fitTabs(main)');await settle();
   for(const palette of ['mono','dark']) {
    const geometry=await inspect(palette);
    if(!baseline){
     check(geometry.fits===!geometry.more,'theme switch must refit tabs '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.whole&&!geometry.scroll,'theme switch must keep tab controls whole '+JSON.stringify({page,width,palette,geometry}));
    }
    results.push({themeSwitch:true,page,width,palette,...geometry});
    if([460,1100].includes(width))await shot(`R5-theme-${page}-${width}-${palette}`);
   }
  }
  // Floating cards share .milestones, but must retain their released title inset.
  for(const [page,path,selector] of [['run-detail','/runs/22222222','.run-side'],['status','/status','aside.milestones']])for(const palette of ['dark','light','mono','color']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:800,deviceScaleFactor:1,mobile:false});
   await client.loaded(path,selector);await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);await settle();
   const panel=await client.evaluate(`(()=>{const side=document.querySelector(${JSON.stringify(selector)}),s=getComputedStyle(side);return {top:s.top,padding:parseFloat(s.paddingTop),inset:side.querySelector('.ms-title').getBoundingClientRect().top-side.getBoundingClientRect().top,border:parseFloat(s.borderTopWidth)};})()`);
   if(!baseline)check(panel.top==='60px'&&panel.padding===0&&Math.abs(panel.inset-panel.border)<=1,'floating card must retain its released title inset '+JSON.stringify({page,palette,panel}));
   results.push({page,palette,panel});await shot(`R6-panel-${page}-1440-${palette}`);
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.evaluate('scrollTo(0,0)');}
 return results;
}
