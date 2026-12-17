import {writeFile,mkdir} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function twoBoxes(client) {
 const fixture=workspaceFixture(),results=[];
 fixture.agents={count:10,by_vendor:{chatgpt:4,claude:6},rows:[]};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 const settle=()=>client.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
 try {
  // The count is a tab, including its link, vendor tooltip and active/zero states.
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues?view=all','.lens-tabs');await client.evaluate('screen.reading');
  const count=await client.evaluate(`(()=>{
   const strip=document.querySelector('[aria-label="Issue views"]'),tabs=[...strip.querySelectorAll('.ltab')],agent=tabs[2];
   return {order:tabs.map(n=>n.classList[1]),tag:agent.tagName,text:agent.textContent,count:agent.querySelector('b')?.textContent,href:agent.getAttribute('href'),title:agent.title,old:!!strip.querySelector('.tab-agents'),colour:getComputedStyle(agent.querySelector('b')||agent).color,peer:getComputedStyle(tabs[0].querySelector('b')).color};
  })()`);
  check(count.order.join(',')==='all,working,agents,review,blocked,idle,merged,backlog,closed'&&count.tag==='A'&&count.text==='Agents10'&&count.count==='10'&&new URL(count.href,'http://fixture.invalid').pathname==='/issues'&&new URL(count.href,'http://fixture.invalid').searchParams.get('agents')==='online'&&new URL(count.href,'http://fixture.invalid').searchParams.get('upstreams')==='*'&&count.title==='ChatGPT 4 · Claude 6'&&!count.old&&count.colour===count.peer,'Agents tab immediately after Working '+JSON.stringify(count));
  await client.evaluate(`document.querySelector('.ltab.agents').focus()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});await client.evaluate('screen.reading');
  check(await client.evaluate(`location.search.includes('agents=online')&&document.querySelector('.ltab.agents[aria-current="page"]')!==null`),'Agents tab keyboard link and selected state');
  await client.evaluate(`workspaceData.agents={count:0,by_vendor:{},rows:[]};refresh(screen)`);
  check(await client.evaluate(`(()=>{const a=document.querySelector('.ltab.agents'),zero=document.querySelector('.ltab.none:not(.agents)');return a.tagName==='A'&&a.querySelector('b').textContent==='0'&&a.classList.contains('none')&&getComputedStyle(a.querySelector('b')).color===getComputedStyle(zero.querySelector('b')).color;})()`),'zero Agents keeps link and muted count');
  results.push({count});
  await client.evaluate(`workspaceData.agents={count:10,by_vendor:{chatgpt:4,claude:6},rows:[]}`);
  // The shared layout must align both header boundaries and equal-height rows.
  for(const page of ['issues','runs'])for(const width of [1440,1024,768,390])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/'+page+'?view=all','.lens-tabs');await client.evaluate('screen.reading');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);await settle();
   const geometry=await client.evaluate(`(()=>{
    const workspace=document.querySelector('.filter-workspace'),list=workspace.querySelector('.list-panel'),side=workspace.querySelector('aside'),strip=list.querySelector('.lens-tabs'),bar=list.querySelector('.list-filter-bar'),title=side.querySelector('.ms-title'),head=list.querySelector('.row.head'),sideHead=side.querySelector('.row.head');
    const rect=n=>{const r=n.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,height:r.height};};
    const rows=[...workspace.querySelectorAll('.issues a.row,.issue-group,.runs a.row,aside .ms-row:not(.priority-row),aside .repo-filter')].filter(n=>n.checkVisibility());
    const styles=[list,side].map(n=>{const s=getComputedStyle(n);return {border:s.borderTopWidth,radius:s.borderTopLeftRadius,shadow:s.boxShadow};});
    const edges=[...list.querySelectorAll('.lens-tabs,.row')].filter(n=>n.checkVisibility()).map(n=>rect(n).bottom),sideEdges=[...side.querySelectorAll('.row')].map(n=>rect(n).bottom).filter(edge=>edge<=rect(list).bottom);
    return {edgesAligned:sideEdges.every(edge=>edges.some(line=>Math.abs(line-edge)<=1)),list:rect(list),side:rect(side),strip:rect(strip),bar:rect(bar),title:rect(title),head:rect(head),sideHead:sideHead?rect(sideHead):null,styles,visible:side.checkVisibility(),rows:rows.map(n=>rect(n).height),wrap:getComputedStyle(strip).flexWrap,overflow:document.documentElement.scrollWidth>innerWidth||strip.scrollWidth>strip.clientWidth,order:!!(list.compareDocumentPosition(side)&Node.DOCUMENT_POSITION_FOLLOWING)};
   })()`);
   check(geometry.visible&&geometry.order&&!geometry.overflow&&geometry.wrap==='nowrap'&&geometry.styles.every(s=>s.border==='1px'&&s.radius==='12px'&&s.shadow!=='none')&&geometry.rows.every(h=>h===37),'two separate floating boxes '+JSON.stringify({page,width,palette,geometry}));
   if(width>=1100)check(geometry.side.left-geometry.list.right===16&&geometry.side.top===geometry.list.top&&geometry.bar.right===geometry.list.right-1&&geometry.title.bottom===geometry.bar.bottom&&(page==='issues'?!geometry.sideHead:geometry.sideHead?.bottom===geometry.head.bottom)&&geometry.edgesAligned,'level lines in both boxes '+JSON.stringify({page,width,palette,geometry}));
   else check(geometry.side.top-geometry.list.bottom===16&&geometry.side.left===geometry.list.left&&geometry.side.right===geometry.list.right,'narrow boxes list first '+JSON.stringify({page,width,palette,geometry}));
   results.push({page,width,palette,geometry});
   if(process.env.TWOBOXES_PICTURES){
    await mkdir(process.env.TWOBOXES_PICTURES,{recursive:true});
    const shot=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:Math.max(1000,await client.evaluate('document.documentElement.scrollHeight')),scale:1}});
    await writeFile(`${process.env.TWOBOXES_PICTURES}/${page}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 await writeFile(client.artifacts+'/two-boxes.json',JSON.stringify(results,null,2)+'\n');
 return results;
}
