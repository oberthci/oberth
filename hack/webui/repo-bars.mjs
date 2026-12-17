import {writeFile,mkdir} from 'node:fs/promises';
import {check,launch} from './cdp.mjs';

export async function repoBars(client) {
 const results=[],widths=[1440,1100,1380,1340,1000,1280,1339,1439,1920,999,768,600,390];
 const settle=()=>client.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
 await client.loaded('/repos?view=all&upstreams=*','.repos .bar');await client.evaluate('screen.reading');
 for(const palette of ['dark','light']) {
  await client.evaluate(`theme(${JSON.stringify(palette)})`);
  for(const width of widths) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});await settle();
   const geometry=await client.evaluate(`(()=>{
    const table=document.querySelector('.repos'),rows=[...table.querySelectorAll('a.row')];
    const when=[...table.querySelectorAll('.repo-when')].filter(n=>n.checkVisibility());
    const textWidth=n=>{const r=document.createRange();r.selectNodeContents(n);return r.getBoundingClientRect().width;};
    return {controls:[...document.querySelectorAll('#upstream-toggle,#theme,#signout')].map(n=>({left:parseFloat(getComputedStyle(n).paddingLeft),right:parseFloat(getComputedStyle(n).paddingRight)})),headings:[...table.querySelectorAll('.head > span')].map(n=>({text:n.textContent,whole:n.scrollWidth<=n.clientWidth})),overflow:document.documentElement.scrollWidth>innerWidth||table.scrollWidth>table.clientWidth,
     when:when.map(n=>({width:n.getBoundingClientRect().width,text:textWidth(n)})),
     rows:rows.map(row=>{const recent=row.querySelector('.recent'),box=recent.getBoundingClientRect(),bars=[...recent.children],last=bars.at(-1)?.getBoundingClientRect();return {height:row.getBoundingClientRect().height,visible:recent.checkVisibility(),width:box.width,headerLeft:table.querySelector('.head > :nth-child(5)').getBoundingClientRect().left, left:box.left,
      newest:!last||Math.abs(last.right-box.right)<=1,fill:bars.length===20?(last.right-bars[0].getBoundingClientRect().left)/box.width:null,first:bars.length===20?bars[0].getBoundingClientRect().left-box.left:null,bars:bars.map((n,i)=>({width:n.getBoundingClientRect().width,height:n.getBoundingClientRect().height,gap:i?n.getBoundingClientRect().left-bars[i-1].getBoundingClientRect().right:null,href:n.getAttribute('href'),title:n.title})),
      visibleBars:bars.filter(n=>{const r=n.getBoundingClientRect();return r.left>=box.left-.5&&r.right<=box.right+.5;}).length};})};
   })()`);
   check(!geometry.overflow&&geometry.rows.every(r=>r.height===37),'repository history keeps one-line facts '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.controls.every(c=>c.left>=8&&c.right>=8),'header control padding before search width '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.headings.every(h=>h.whole),'repository headings must stay whole '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.rows.every(r=>r.visible&&r.width>=6)&&Math.max(...geometry.when.map(r=>r.width))-Math.max(...geometry.when.map(r=>r.text))<=1,'history visible and When intrinsic '+JSON.stringify({width,palette,geometry}));
   check(geometry.rows.every(r=>r.bars.every(b=>b.width>=6&&b.width<=7&&b.height===20&&b.width<b.height/2&&(b.gap===null||Math.abs(b.gap-2)<.1))),'fixed upright history bars and equal gaps '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.rows.every(r=>r.width<=178.1&&Math.abs(r.headerLeft-r.left)<.1&&(!r.fill||Math.abs(r.width-178)<.1&&r.visibleBars===20)),'history column fits twenty books and its heading '+JSON.stringify({width,palette,geometry}));
   check(geometry.rows.every(r=>r.visible&&r.width>=6&&r.newest),'newest history retained at right edge '+JSON.stringify({width,palette,geometry}));
   results.push({width,palette,...geometry});
   if(process.env.REPOBARS_PICTURES){
    await mkdir(process.env.REPOBARS_PICTURES,{recursive:true});
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(`${process.env.REPOBARS_PICTURES}/repos-${palette}-${width}.png`,Buffer.from(shot.data,'base64'));
   }
  }
 }
 // Real viewport widths exercise the CSS media query boundaries, including 1340..1439.
 for(let width=1000;width<=1920;width++) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  const visible=await client.evaluate(`[...document.querySelectorAll('.repos a.row .recent')].every(n=>n.checkVisibility()&&n.getBoundingClientRect().width>=6)&&document.documentElement.scrollWidth<=innerWidth`);
  check(visible,'repository history viewport sweep at '+width);
 }
 results.push({clipping:await clippedHistory(client),appearance:await repoAppearance(client),empty:await emptyHistory(client)});
 await writeFile(client.artifacts+'/repo-bars.json',JSON.stringify({viewportSweep:{from:1000,to:1920,step:1},results},null,2)+'\n');
 return results;
}

export async function repoAppearance(client) {
 const results=[];
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/repos?view=all&upstreams=*','.repos .bar');await client.evaluate('screen.reading');
 for(const palette of ['dark','light'])for(const hovered of [false,true]) {
  await client.evaluate(`theme(${JSON.stringify(palette)})`);
  const pointer=hovered?await client.evaluate(`(()=>{const r=document.querySelector('.repos a.row').getBoundingClientRect();return {x:r.x+30,y:r.y+10};})()`):{x:0,y:0};
  await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',...pointer});
  const facts=await client.evaluate(`(()=>{
   const table=document.querySelector('.repos'),saved=table.style.gridTemplateColumns,after=getComputedStyle(table).gridTemplateColumns.split(' ').map(parseFloat);
   table.style.removeProperty('grid-template-columns');const before=getComputedStyle(table).gridTemplateColumns.split(' ').map(parseFloat);table.style.gridTemplateColumns=saved;
   const context=document.createElement('canvas').getContext('2d'),rgb=colour=>{context.fillStyle=colour;context.fillRect(0,0,1,1);return [...context.getImageData(0,0,1,1).data].slice(0,3);};
   const luminance=colour=>colour.reduce((sum,c,i)=>{c/=255;return sum+(c<=.04045?c/12.92:((c+.055)/1.055)**2.4)*[.2126,.7152,.0722][i];},0),panel=rgb(getComputedStyle(table.closest('.list-panel')).backgroundColor),background=luminance(panel);
   return {before,after,colours:['passed','failed','running','other'].map(kind=>{const bar=table.querySelector('.bar.'+kind),style=getComputedStyle(bar),fill=rgb(style.backgroundColor),light=luminance(fill),surface=getComputedStyle(bar.parentElement).backgroundColor;return {kind,ink:style.getPropertyValue('--history-ink').trim()||'50%',fill,panel,opaque:surface!=='rgba(0, 0, 0, 0)'&&JSON.stringify(rgb(surface))===JSON.stringify(panel),opacity:style.opacity,contrast:(Math.max(light,background)+.05)/(Math.min(light,background)+.05),height:bar.getBoundingClientRect().height,border:style.borderTopWidth};})};
  })()`);
  check(Math.abs(facts.after[4]-194)<.1&&Math.abs(facts.after[5]-facts.before[5]-(facts.before[4]-194))<.1&&facts.after.slice(0,4).every((n,i)=>Math.abs(n-facts.before[i])<.1),'unused history width goes to Reason '+JSON.stringify({palette,facts}));
  check(facts.colours.every(c=>c.opaque&&c.opacity==='1'&&c.contrast>=3&&c.height===20&&c.border==='0px'),'soft history fill contrast and height '+JSON.stringify({palette,hovered,facts}));
  results.push({palette,hovered,...facts});
 }
 await writeFile(client.artifacts+'/repo-appearance.json',JSON.stringify(results,null,2)+'\n');
 return results;
}

// A narrow window clips old runs while retaining each fixed-width newest link.
async function clippedHistory(parent) {
 const client=await launch({artifacts:parent.artifacts+'/history-pointer'});
 try {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/repos?view=all&upstreams=*','.repos .bar');await client.evaluate('screen.reading');
 const facts=await client.evaluate(`(()=>{
  const recent=document.querySelector('.repos .recent'),saved=recent.style.width;
  recent.style.width='61px';const box=recent.getBoundingClientRect(),bars=[...recent.children].map(n=>n.getBoundingClientRect());
  const result={count:bars.length,first:bars[0].left-box.left,last:bars.at(-1).right-box.right,widths:bars.map(b=>b.width),visible:bars.filter(b=>b.left>=box.left&&b.right<=box.right).length};
  recent.style.width=saved;return result;
 })()`);
 check(facts.count===20&&facts.first<0&&Math.abs(facts.last)<.1&&facts.widths.every(w=>w===7)&&facts.visible===7,'oldest bars clipped first without stretching '+JSON.stringify(facts));
 const positions=()=>[...document.querySelectorAll('.repos .row,.repos .row > *,.repos .bar')].map(n=>{const {x,y,width,height}=n.getBoundingClientRect();return {x,y,width,height};});
 for(const coarse of [false,true])for(const palette of ['dark','light']) {
  if(coarse)await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1});
  check(await client.evaluate(coarse?`matchMedia('(hover:none) and (pointer:coarse)').matches`:`matchMedia('(hover:hover) and (pointer:fine)').matches`),'history fixture must exercise the requested pointer capability');
  await client.evaluate(`theme(${JSON.stringify(palette)})`);
  const baseline=await client.evaluate(`(${positions})()`);
  const pointer=await client.evaluate(`(()=>{const r=document.querySelector('.repos .bar:last-child').getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2};})()`);
  await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',...pointer});
  const hover=await client.evaluate(`(()=>{const n=document.querySelector('.repos .bar:last-child');return getComputedStyle(n).backgroundColor===getComputedStyle(n).color;})()`);
  await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',x:0,y:0});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
  const focus=await client.evaluate(`(()=>{const row=document.querySelector('.repos a.row'),bar=row.querySelector('.bar:last-child');row.focus();const direct=()=>getComputedStyle(bar).backgroundColor===getComputedStyle(bar).color;const rowFocus=direct();bar.focus();const barFocus=direct();bar.blur();fitTabs(main);return {rowFocus,barFocus,geometry:(${positions})()};})()`);
  check(hover===!coarse&&focus.rowFocus&&focus.barFocus,'history hover follows capability and keyboard focus restores colour '+JSON.stringify({coarse,palette,hover,focus}));
  check(JSON.stringify(baseline)===JSON.stringify(focus.geometry),'history interactions and refit cause no layout shift');
 }
 return facts;
 } finally {await client.close();}
}

async function emptyHistory(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const historyFetch=window.fetch;
  window.fetch=async(path,options)=>{
   const response=await historyFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/repos'||!response.ok)return response;
   const page=await response.json();page.repositories=[];return new Response(JSON.stringify(page));
  };`});
 const results=[];
 try {
  for(const width of [1440,390]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/repos?view=all&upstreams=*','.repos .empty');await client.evaluate('screen.reading');
   const geometry=await client.evaluate(`(()=>{fitTabs(main);const table=document.querySelector('.repos');return {columns:getComputedStyle(table).gridTemplateColumns.split(' ').map(parseFloat),rows:table.querySelectorAll('a.row').length,overflow:document.documentElement.scrollWidth>innerWidth};})()`);
   check(!geometry.rows&&!geometry.overflow&&geometry.columns.every(Number.isFinite),'empty repository history still fits '+JSON.stringify({width,geometry}));
   results.push({width,...geometry});
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 await client.loaded('/repos?view=all&upstreams=*','.repos .bar');await client.evaluate('screen.reading');
 return results;
}
