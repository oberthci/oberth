import {writeFile,mkdir} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {headerLabel} from './header-labels.mjs';
import {applyFontSet} from './font-sets.mjs';
import {measureRuleLayout} from './rule-layout.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function milestoneToolbar(client,{baseline=false,shots=client.artifacts}={}) {
 await mkdir(shots,{recursive:true});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())+`
  window.toolbarCounts=[1,176,0];
  const toolbarFetch=fetch;window.fetch=async(path,options)=>{
   const response=await toolbarFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/issues')return response;
   const page=await response.json();
   for(const [index,key] of ['high','medium','low'].entries())page.counts[key]=toolbarCounts[index];
   return new Response(JSON.stringify(page));
  };`}),results=[];
 try {
  for(const hasTouch of [false,true])for(const font of ['nimbus','liberation'])for(const width of [320,375,390,760,761,820,1024,1099,1100,1101,1199,1280,1339,1340,1440,1920]) {
   await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:hasTouch,maxTouchPoints:1});
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all&upstreams=*','.milestone-title');await client.evaluate('screen.reading');
   await applyFontSet(client,font);
   for(const palette of ['light','dark'])for(const counts of [[0,11,0],[1,176,0],[123,456,789]]) {
    await client.evaluate(`theme(${JSON.stringify(palette)});toolbarCounts=${JSON.stringify(counts)};refresh(screen)`);
    const facts=await client.evaluate(`(()=>{
     const box=n=>{const r=n.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:r.width,height:r.height,center:r.top+r.height/2};};
     const header=document.querySelector('.milestone-title'),search=header.querySelector('.milestone-search');
     return {coarse:matchMedia('(pointer:coarse)').matches,searchFont:parseFloat(getComputedStyle(search).fontSize),header:box(header),search:box(search),side:box(header.closest('aside')),list:box(document.querySelector('.issue-list')),
      placeholders:[...document.querySelectorAll('.filter-input')].filter(n=>n.checkVisibility()).map(n=>(${headerLabel.toString()})(n,n.parentElement,innerWidth)),
      overflow:document.documentElement.scrollWidth>innerWidth,
      priorities:[...header.querySelectorAll('.priority-toggle')].filter(n=>n.checkVisibility()).map(n=>{
       const r=box(n),s=getComputedStyle(n),gap=box(n.querySelector('b')).left-box(n.querySelector('.priority-name')).right;
       return {...r,gap,fontSize:parseFloat(s.fontSize),selected:n.getAttribute('aria-pressed'),underline:s.boxShadow,whole:[...n.children].every(c=>{const range=document.createRange();range.selectNodeContents(c);const ink=range.getBoundingClientRect();return ink.left>=r.left-.5&&ink.right<=r.right+.5;})};
      }),
      titles:[...document.querySelectorAll('.issues a.row')].map(row=>({id:row.dataset.key,width:row.querySelector('.issue-title').getBoundingClientRect().width,height:row.getBoundingClientRect().height}))};
    })()`);
    const rules=await measureRuleLayout(client,{rowProfile:'workspace'}),context=JSON.stringify({hasTouch,font,width,palette,counts,facts,rules});
    results.push({hasTouch,font,width,palette,counts,facts,rules});
    if(!baseline){
     check(facts.coarse===hasTouch&&(!hasTouch||facts.searchFont>=16),'touch pass must use coarse pointer and the 16px input font '+context);
     check(facts.placeholders.length===2&&facts.placeholders.every(p=>p.whole),'filter-input placeholders must be whole '+context);
     check(facts.header.height===44,'milestone toolbar must stay 44px '+context);
     check(!facts.overflow&&facts.search.height===28&&facts.search.width>=80,'milestone search must retain usable bounds '+context);
     if(width>=1100) {
      check(facts.priorities.every(p=>p.gap>=3),'priority names and counts must have a visible gap '+context);
      check(facts.priorities.every(p=>p.fontSize>=11),'priority labels must retain the 11px font floor '+context);
      check(facts.priorities.length===3&&facts.priorities.every(p=>p.height===28&&Math.abs(p.center-facts.search.center)<.5),'priority/search shared baseline '+context);
      check(facts.priorities.every(p=>p.whole)&&facts.priorities.slice(1).every((p,i)=>p.left-facts.priorities[i].right>=4)&&facts.search.left-facts.priorities.at(-1).right>=4,'priority labels, counts and search must not overlap '+context);
      check(facts.priorities.every(p=>p.selected!=='true'||p.underline!=='none'),'each selected priority retains its underline '+context);
     }
     check([facts.search,...facts.priorities].every(r=>r.left>=facts.header.left&&r.right<=facts.header.right&&r.top>=facts.header.top&&r.bottom<=facts.header.bottom),'toolbar controls stay inside their header '+context);
     if(width>=1100&&width<1340)check(facts.side.width===(hasTouch?320:264),'toolbar retains its pointer-specific column width '+context);
     check(facts.titles.length>0&&facts.titles.every(t=>t.height===37),'issue rows remain one line '+context);
     check(!rules.failures.length,'unchanged workspace rules must accept the toolbar '+context);
    }
    if(font==='nimbus'&&counts[0]===1&&[1100,1280,1339].includes(width)) {
     const picture=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(`${shots}/F1-${baseline?'before':'after'}-${hasTouch?'touch':'mouse'}-${width}-${palette}.png`,Buffer.from(picture.data,'base64'));
    }
   }
  }
  // Only the milestone toolbar needs the wider touch column; Runs shares .filter-body and keeps 264px.
  for(const hasTouch of [false,true])for(const width of [1100,1339]) {
   await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:hasTouch,maxTouchPoints:1});
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs','.runs a.row');
   const side=await client.evaluate(`document.querySelector('.runs-workspace > aside').getBoundingClientRect().width`);
   if(!baseline)check(side===264,'Runs sidebar keeps its compact width on every pointer '+JSON.stringify({hasTouch,width,side}));
  }
 } finally {
  await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:false});
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 }
 await writeFile(`${shots}/F1-${baseline?'before':'after'}.json`,JSON.stringify(results,null,2)+'\n');
 return results;
}
