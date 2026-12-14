import {writeFile,mkdir} from 'node:fs/promises';
import {check} from './cdp.mjs';

export async function repoBars(client) {
 const results=[],widths=[1440,1380,1340,1000,1280,1339,1439,1920,999,768,600,390];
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
     rows:rows.map(row=>{const recent=row.querySelector('.recent'),box=recent.getBoundingClientRect(),bars=[...recent.children],last=bars.at(-1)?.getBoundingClientRect();return {height:row.getBoundingClientRect().height,visible:recent.checkVisibility(),width:box.width,
      newest:!last||Math.abs(last.right-box.right)<=1,fill:bars.length===20?(last.right-bars[0].getBoundingClientRect().left)/box.width:null,first:bars.length===20?bars[0].getBoundingClientRect().left-box.left:null,bars:bars.map(n=>({width:n.getBoundingClientRect().width,href:n.getAttribute('href'),title:n.title})),
      visibleBars:bars.filter(n=>{const r=n.getBoundingClientRect();return r.left>=box.left-.5&&r.right<=box.right+.5;}).length};})};
   })()`);
   check(!geometry.overflow&&geometry.rows.every(r=>r.height===37),'repository history keeps one-line facts '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.controls.every(c=>c.left>=8&&c.right>=8),'header control padding before search width '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.headings.every(h=>h.whole),'repository headings must stay whole '+JSON.stringify({width,palette,geometry}));
   if(width>=1000)check(geometry.rows.every(r=>r.visible&&r.width>=8)&&Math.max(...geometry.when.map(r=>r.width))-Math.max(...geometry.when.map(r=>r.text))<=1,'history visible and When intrinsic '+JSON.stringify({width,palette,geometry}));
   if([1440,1380].includes(width))check(geometry.rows.every(r=>r.bars.every(b=>b.width>=16)&&(!r.fill||r.fill>=.95&&Math.abs(r.first)<=1)),'twenty history places fill the column '+JSON.stringify({width,palette,geometry}));
   if(width>=1280)check(geometry.rows.every(r=>r.bars.every(b=>b.width>=8)),'history bars at least 8px '+JSON.stringify({width,palette,geometry}));
   check(geometry.rows.every(r=>r.visible&&r.width>=8&&r.newest),'newest history retained at right edge '+JSON.stringify({width,palette,geometry}));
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
  const visible=await client.evaluate(`[...document.querySelectorAll('.repos a.row .recent')].every(n=>n.checkVisibility()&&n.getBoundingClientRect().width>=8)&&document.documentElement.scrollWidth<=innerWidth`);
  check(visible,'repository history viewport sweep at '+width);
 }
 results.push({appearance:await repoAppearance(client)});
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
  check(Math.abs(facts.after[4]-.8*facts.before[4])<.1&&Math.abs(facts.after[5]-facts.before[5]-.2*facts.before[4])<.1,'twenty percent of history goes to Why '+JSON.stringify({palette,facts}));
  check(facts.colours.every(c=>c.opaque&&c.opacity==='1'&&c.contrast>=3&&c.height===12&&c.border==='0px'),'soft history fill contrast and height '+JSON.stringify({palette,hovered,facts}));
  results.push({palette,hovered,...facts});
 }
 await writeFile(client.artifacts+'/repo-appearance.json',JSON.stringify(results,null,2)+'\n');
 return results;
}
