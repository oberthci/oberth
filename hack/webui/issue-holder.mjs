import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';

// Whole Agent facts have the same home in every tab, the milestone list and detail.
export async function issueHolder(client) {
 step('whole Agent names and separator spaces');
 const results=[];
 for(const [sans,mono] of [['Nimbus Sans','Noto Mono'],['Liberation Sans','Liberation Mono']]) {
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   addEventListener('DOMContentLoaded',()=>{
    const sheet=new CSSStyleSheet();
    sheet.replaceSync(':root{--mono:"${mono}"}body{font-family:"${sans}"}');document.adoptedStyleSheets=[sheet];
   });`});
  try {
   for(const width of [320,375,520,700,819,820,1000,1440]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    for(const path of [...['all','working','review','blocked','idle','merged','backlog','closed'].map(view=>'/issues?view='+view+'&upstreams=*'),'/issues?kind=milestone&view=all&upstreams=*','/issues/71?upstreams=*']) {
     await client.loaded(path,path.startsWith('/issues/71')?'.issue .holder':'.issues');await client.evaluate('screen.reading');
     const metrics=await client.evaluate(`(()=>{
      const whole=node=>{const box=node.getBoundingClientRect(),range=document.createRange();let left=box.left,right=box.right,top=box.top,bottom=box.bottom;for(let parent=node.parentElement;parent;parent=parent.parentElement){const style=getComputedStyle(parent),edge=parent.getBoundingClientRect();if(['hidden','clip','auto','scroll'].includes(style.overflowX)){left=Math.max(left,edge.left);right=Math.min(right,edge.right);}if(['hidden','clip','auto','scroll'].includes(style.overflowY)){top=Math.max(top,edge.top);bottom=Math.min(bottom,edge.bottom);}}range.selectNodeContents(node);return [...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=left-.5&&r.right<=right+.5&&r.top>=top-.5&&r.bottom<=bottom+.5);};
      const shown=node=>node.checkVisibility();
      return {overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,
       holders:[...document.querySelectorAll('.issues a.row > .holder,.issue .holder')].map(node=>({text:node.textContent,visible:shown(node),name:node.querySelector('.holder-name')?.textContent,nameWhole:!shown(node)||!node.querySelector('.holder-name')||whole(node.querySelector('.holder-name'))&&getComputedStyle(node.querySelector('.holder-name')).textOverflow!=='ellipsis',age:node.querySelector('.holder-age')?.checkVisibility()})),
       joined:[...document.querySelectorAll('.holder,.group-count,.issue-reason')].filter(shown).map(node=>({text:(node.matches('.holder')&&node.querySelector('.holder-age')&&!node.querySelector('.holder-age').checkVisibility()?node.querySelector('.holder-name').textContent:node.textContent).trim(),rendered:node.innerText.replace(/\\n/g,'').trim()})),
       labelsWhole:[...document.querySelectorAll('.issues .issue-label')].filter(shown).every(whole),
       misplaced:document.querySelectorAll('.issue-title .holder').length,
       prior:document.querySelector('.issues [data-key="70"] > .holder')?.textContent,
       named:document.querySelector('.issues [data-key="71"] > .holder .holder-name')?.textContent};
     })()`);
     results.push({sans,width,path,...metrics});
     await writeFile(client.artifacts+'/issue-holder.json',JSON.stringify(results,null,2)+'\n');
     const context=JSON.stringify(results.at(-1));
     check(!metrics.misplaced&&(!['/issues?view=all&upstreams=*','/issues?view=idle&upstreams=*'].includes(path)||metrics.prior==='was previous-worker, 3h'),'previous Agent must have one home in the Agent cell '+context);
     check(metrics.holders.every(h=>h.visible),'Agent column must show at every width '+context);
     check(metrics.holders.every(h=>h.nameWhole),'Agent names must stay whole '+context);
     check(metrics.holders.every(h=>!h.name||h.age===(width>=820||path.startsWith('/issues/71'))),'Agent ages hide below 820 in lists '+context);
     check(metrics.joined.every(n=>n.text===n.rendered),'Agent and group separator spaces must survive layout '+context);
     check(metrics.labelsWhole,'issue labels must be whole or hidden '+context);
     check(!metrics.overflow,'whole Agent names must fit the page '+context);
     if(['/issues?view=all&upstreams=*','/issues?view=working&upstreams=*'].includes(path))check(metrics.named==='agent-b@builder','#71 must read agent-b@builder whole '+context);
    }
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 return {cases:results.length};
}
