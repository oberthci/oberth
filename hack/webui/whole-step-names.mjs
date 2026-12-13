import {writeFile,readFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function wholeStepNames(client,state) {
 const yaml=(await Promise.all(['build','release','walk-vm'].map(file=>readFile(new URL('../../.oberth/'+file+'.yaml',import.meta.url),'utf8')))).join('\n');
 const names=[...new Set([...yaml.matchAll(/- \{name: ([a-z0-9-]+), template:/g)].map(m=>m[1]).concat('scan-go-binaries'))];
 const results=[];
 for(const width of [320,360,375,600,699,700,768,1280]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  for(const gutter of [15,17]) {
  await classicScrollbar(client,gutter);
  for(const font of ['Noto Mono','Liberation Mono'])for(const palette of ['auto','light','dark','mono','color']) {
   const cases=await client.evaluate(`(async()=>{
    theme(${JSON.stringify(palette)});main.style.setProperty('--mono',${JSON.stringify(font)});await document.fonts.ready;
    const original=screen.logStep,result=[],rail=document.querySelector('.run-workspace .steps');
    const rows=[...rail.querySelectorAll('.step-name')].map(n=>[n,n.textContent]);
    for(const name of ${JSON.stringify(names)}) {
     for(const [node] of rows)node.textContent=name;fitStepRail();
     replace(screen.logHeader,stepHeader({...original,name},screen));await Promise.resolve();
     const line=document.querySelector('.log-line');line.scrollIntoView({block:'center'});
     const whole=node=>{const range=document.createRange();range.selectNodeContents(node);const text=range.getBoundingClientRect(),box=node.getBoundingClientRect();return text.width<=box.width&&text.left>=box.left&&text.right<=box.right;};
     const box=line.getBoundingClientRect(),first=document.querySelector('.loghead .primary'),br=first.getBoundingClientRect();
     result.push({name,whole:whole(line.querySelector('h2')),rail:[...rail.querySelectorAll('.step-name')].every(n=>whole(n)&&n.getBoundingClientRect().right<=rail.getBoundingClientRect().right),facts:[...line.querySelectorAll(".step-status,.step-start,.step-attempt,.step-size,.step-pod")].filter(n=>n.checkVisibility()).every(whole),apart:(()=>{const at=[...line.querySelectorAll("h2,.step-status,.step-start,.step-attempt,.step-size,.step-pod,.log-tools button")].filter(n=>n.checkVisibility()).map(n=>{const range=document.createRange();range.selectNodeContents(n);return range.getBoundingClientRect();});return at.every((r,i)=>!i||r.left-at[i-1].right>=3);})(),height:box.height,action:first.checkVisibility()&&br.right<=box.right,tools:['Raw','Copy'].every(text=>[...document.querySelectorAll('.loghead button')].some(n=>n.textContent===text&&n.checkVisibility()&&n.getBoundingClientRect().right<=box.right)),clear:[...rail.querySelectorAll('.row')].every(n=>{const d=n.querySelector('.duration');return !d.checkVisibility()||d.getBoundingClientRect().left>=n.querySelector('.step-label').getBoundingClientRect().right;}),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,font:parseFloat(getComputedStyle(line.querySelector('h2')).fontSize)});
    }
    for(const [node,text] of rows)node.textContent=text;
    replace(screen.logHeader,stepHeader(original,screen));return result;
   })()`);
   results.push({width,gutter,font,palette,cases});
  }
 }
 }
 check(results.every(r=>r.cases.every(c=>c.facts)),'visible header facts must be whole '+JSON.stringify(results.flatMap(r=>r.cases.filter(c=>!c.facts).map(c=>({...c,width:r.width,font:r.font})))));
 check(results.every(r=>r.cases.every(c=>c.apart)),'header facts and actions must not touch '+JSON.stringify(results.flatMap(r=>r.cases.filter(c=>!c.apart).map(c=>({...c,width:r.width,font:r.font})))));
 await writeFile(client.artifacts+'/whole-step-names-'+state+'.json',JSON.stringify(results,null,2)+'\n');
 check(results.every(r=>r.cases.every(c=>c.whole&&c.rail&&c.clear&&c.height===42&&c.action&&c.tools&&!c.overflow&&c.font>=11)),'authored step name must stay whole beside first action '+JSON.stringify(results.flatMap(r=>r.cases.filter(c=>!c.whole||!c.rail||!c.clear||!c.action||!c.tools||c.overflow).map(c=>({...c,width:r.width,font:r.font})))));
 const clocks=[];
 for(const width of [375,414,768,1280]){
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  clocks.push(...await client.evaluate(`(async()=>{
   const original=screen.logStep,result=[];
   for(const name of ${JSON.stringify(names)}) {
    replace(screen.logHeader,stepHeader({...original,name,started_at:new Date(Date.now()-9000).toISOString(),finished_at:undefined},screen));await Promise.resolve();
    const line=document.querySelector('.log-line'),node=line.querySelector('.duration'),before=node.checkVisibility();
    node.dataset.start=new Date(Date.now()-3599000).toISOString();refreshTimes();
    const h=line.querySelector('h2'),range=document.createRange();range.selectNodeContents(h);
    result.push({width:${width},name,before,after:node.checkVisibility(),needs:range.getBoundingClientRect().width,shown:h.getBoundingClientRect().width});
   }
   replace(screen.logHeader,stepHeader(original,screen));return result;
  })()`));
 }
 check(clocks.some(c=>c.before&&!c.after)&&clocks.every(c=>c.shown>=c.needs),'a growing duration must not cut the step name '+JSON.stringify(clocks.filter(c=>c.shown<c.needs)));
 return results;
}
