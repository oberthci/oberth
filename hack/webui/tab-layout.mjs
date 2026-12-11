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
 try {
  for(const page of ['repos','runs','issues'])for(const palette of ['dark','light']) {
   await client.loaded('/'+page+'?view=all','.lens-tabs');await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   for(const width of [...new Set([360,380,600,700,1100,1440,...Array.from({length:26},(_,i)=>320+i*20)])]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});await settle();
    const geometry=await client.evaluate(`(()=>{
     const strip=document.querySelector('.lens-tabs'),tabs=[...strip.querySelectorAll('.ltab')],more=strip.querySelector('.tab-more'),r=strip.getBoundingClientRect();
     const actual={more:!!more?.checkVisibility(),visible:tabs.filter(n=>n.checkVisibility()).length,choices:more?more.options.length-1:0,scroll:strip.scrollWidth>strip.clientWidth};
     // Probe the actual full labels and rendered controls, independently of the folding rule.
     const saved=[...strip.children].map(n=>[n,n.getAttribute('style')]);
     for(const tab of tabs)tab.style.setProperty('display','inline-flex','important');
     if(more)more.style.setProperty('display','none','important');
     const agents=strip.querySelector('.tab-agents');if(agents){agents.style.setProperty('position','static','important');agents.style.setProperty('flex','none','important');}
     const children=[...strip.children].filter(n=>n.checkVisibility()),boxes=children.map(n=>n.getBoundingClientRect());
     const fits=children.every((n,i)=>boxes[i].left>=r.left-.5&&boxes[i].right<=r.right+.5&&n.scrollWidth<=n.clientWidth)&&boxes.slice(1).every((b,i)=>b.left>=boxes[i].right-.5);
     for(const [node,style] of saved){node.style.cssText=style||'';if(style===null)node.removeAttribute('style');}
     const pieces=[...strip.children].filter(n=>n.checkVisibility()).map(n=>{const b=n.getBoundingClientRect();return {class:n.className,left:b.left,right:b.right,scroll:n.scrollWidth,client:n.clientWidth};});
     const whole=pieces.every(n=>n.left>=r.left-.5&&n.right<=r.right+.5&&n.scroll<=n.client);
     return {...actual,fits,whole,pieces,total:tabs.length,probe:children.map((n,i)=>({text:n.textContent.slice(0,20),left:boxes[i].left,right:boxes[i].right})),archive:!!strip.querySelector('.archive-choice')?.checkVisibility(),titleLink:!!document.querySelector('.run-side .ms-title a'),title:document.querySelector('.run-side .ms-title')?.firstChild.textContent};
    })()`);
    if(!baseline){
     check(!geometry.fits||!geometry.more&&geometry.visible===geometry.total,'tabs that fit must not fold into More '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.fits||geometry.more&&geometry.choices===geometry.total,'overflow must retain every tab in More '+JSON.stringify({page,width,palette,geometry}));
     check(geometry.whole&&!geometry.scroll,'measured tab layout must keep controls whole '+JSON.stringify({page,width,palette,geometry}));
     if(page==='repos')check(geometry.archive===(width>360),'only the rendered archive control consumes space');
     if(page==='runs')check(geometry.title==='Repositories'&&!geometry.titleLink,'Runs filter title must be plain text');
    }
    results.push({page,width,palette,...geometry});
    if([360,380,600,700,1100,1440].includes(width))await shot(`R4-tabs-${page}-${width}-${palette}`);
    if(width>=1100&&page!=='repos') {
     const before=await client.evaluate(`document.querySelector('aside.milestones').getBoundingClientRect().top`);
     await client.evaluate('scrollTo(0,500)');await settle();
     const sticky=await client.evaluate(`(()=>{const side=document.querySelector('aside.milestones'),list=document.querySelector('.filter-results'),r=side.getBoundingClientRect(),body=document.querySelector('.filter-body').getBoundingClientRect();return {position:getComputedStyle(side).position,top:r.top,bottom:r.bottom,bodyBottom:body.bottom,listTop:list.getBoundingClientRect().top,scroll:scrollY,rows:list.querySelectorAll('a.row').length};})()`);
     if(!baseline)check(sticky.rows>=50&&sticky.scroll===500&&before>100&&sticky.position==='sticky'&&Math.abs(sticky.top-60)<=1&&sticky.listTop<0&&sticky.bottom<=sticky.bodyBottom+1,'filter must stick while the long list scrolls '+JSON.stringify({page,width,palette,before,sticky}));
     await shot(`R4-sticky-${page}-${width}-${palette}`);results.push({page,width,palette,sticky});
     await client.evaluate('scrollTo(0,0)');await settle();
    }
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.evaluate('scrollTo(0,0)');}
 return results;
}
