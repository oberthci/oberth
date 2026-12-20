import {ruleLayout} from './rule-layout.mjs';
import {assertFontSet} from './font-sets.mjs';
import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {statusFacts} from './status-facts.mjs';
import {headerLabel} from './header-labels.mjs';
import {pageOverflow} from './page-overflow.mjs';

const pages=[['issues','/issues?q=is:open','.issues'],['status','/status','.server-facts'],['runs','/runs?view=all','.runs'],['repos','/repos?view=all','.repos'],['issue-detail','/issues/12154','.issue'],['run-detail','/runs/22222222','.run-identity']];
const palettes=['dark','light'];
const edges=[320,359,360,399,400,599,600,759,760,999];
const releaseWidths=[1000,1001,1039,1040,1066,1067,1099];
export const narrowWidths=[...new Set([...Array.from({length:17},(_,index)=>320+index*40),...edges,768,...releaseWidths,1100,1180,1199,1200,1210,1215,1219,1220,1221,1225,1240,1260,1279,1280,1281,1299,1300,1301,1440])].sort((a,b)=>a-b);
const fullWidths=new Set([...edges,...releaseWidths,1220,1299,1300,1301]);
const matrix=palettes.flatMap(palette=>[15,17].map(gutter=>({palette,gutter})));
const cases=[];
const add=(page,width,variants)=>{const [,path,selector]=pages.find(([name])=>name===page);for(const variant of variants)cases.push({page,path,selector,width,...variant});};
// Repositories makes the longest tab active. Other routes need route coverage,
// not another copy of the complete shared-header palette/scrollbar matrix.
for(const [index,width] of narrowWidths.entries())add('repos',width,fullWidths.has(width)?matrix:[{palette:width===1000?'dark':palettes[index%palettes.length],gutter:17}]);
for(const width of [320,359,360,399,400,599,600,768,999,1440])add('status',width,palettes.map(palette=>({palette,gutter:17})));
for(const width of [320,600])add('status',width,[{palette:'dark',gutter:15}]);
for(const [index,[page]] of pages.entries())if(page!=='repos')for(const width of [320,999,1000,1099,1220,1440])add(page,width,[{palette:width===1220?'dark':page==='issue-detail'&&width===320?'light':palettes[index%palettes.length],gutter:17}]);
add('issues',320,palettes.map(palette=>({palette,gutter:17})));
for(const width of [340,360])add('issue-detail',width,[{palette:'light',gutter:17}]);
export const viewportCases=[...new Map(cases.map(item=>[[item.page,item.width,item.gutter,item.palette].join('/'),item])).values()];
const groups=new Map();
for(const {palette,...item} of viewportCases){const key=[item.page,item.width,item.gutter].join('/');if(!groups.has(key))groups.set(key,{...item,palettes:[]});groups.get(key).palettes.push(palette);}

// A nonzero measured gutter makes this independent of the host's scrollbar preference.
export async function classicScrollbar(client,gutter=15) {
 await client.cdp('DOM.enable');await client.cdp('CSS.enable');
 const {frameTree}=await client.cdp('Page.getFrameTree');
 const {styleSheetId}=await client.cdp('CSS.createStyleSheet',{frameId:frameTree.frame.id,force:true});
 await client.cdp('CSS.setStyleSheetText',{styleSheetId,text:`html { overflow-y: scroll !important; scrollbar-gutter: stable !important; scrollbar-color: auto !important; } html::-webkit-scrollbar { width:${gutter}px; height:${gutter}px; }`});
 await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
}

export async function narrowViewport(client) {
 const results=[];
 for(const width of [320,390,700,1000,1480])for(const palette of palettes){
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  for(const [path,selector] of [['/issues/42','.issue-head'],['/issues/42?tab=activity','.issue-event'],['/runs/22222222','.run-head h1']]) {
   await client.loaded(path,selector);
   await classicScrollbar(client,17);
   await client.evaluate(`theme("${palette}")`);
   const page=await client.evaluate(`({usable:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth,
    header:document.querySelector(".hd").getBoundingClientRect().right})`);
   check(page.scroll<=page.usable && page.header<=page.usable,'detail viewport overflow '+JSON.stringify({width,palette,path,page}));
   await ruleLayout(client,{path,width,palette});
   results.push({width,palette,path,page});
  }
 }
 await client.cdp('Emulation.clearDeviceMetricsOverride');
 return results;
}

export function headerRoom(header,clientWidth) {
 const style=getComputedStyle(header),children=[...header.children].filter(n=>n.checkVisibility());
 const last=Math.max(0,...children.map(n=>n.getBoundingClientRect().right));
 let room=clientWidth-last-parseFloat(style.paddingRight);
 if(style.display==='flex') {
  const server=header.querySelector('#server'),previous=server.previousElementSibling;
  room+=server.getBoundingClientRect().left-previous.getBoundingClientRect().right-parseFloat(style.columnGap);
 } else {
  const brand=header.querySelector('.brand'),range=document.createRange();range.selectNodeContents(brand);
  room+=brand.getBoundingClientRect().width-range.getBoundingClientRect().width;
 }
 return room;
}

// The full geometry matrix already covers the other requested edges. These
// missing edges need header measurements, not another full page/rule matrix.
export async function headerRoomSweep(client) {
 const results=[];
 try {
  await client.loaded('/repos?view=all','.repos');await client.evaluate('screen.reading');
  for(const palette of palettes)await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready`);
  for(const gutter of [15,17]){
   await classicScrollbar(client,gutter);
   for(const width of [700,1100]){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
    const samples=await client.evaluate(`(()=>{
     return ${JSON.stringify(palettes)}.map(palette=>{
      document.querySelector('#server .ver').textContent='v0.30.100-rc.12';theme(palette);dispatchEvent(new Event('resize'));
      const root=document.documentElement,h=document.querySelector('header');
      return {palette,padding:[...h.querySelectorAll('#theme,#signout,#upstream-toggle')].map(n=>parseFloat(getComputedStyle(n).paddingLeft)),room:(${headerRoom.toString()})(h,root.clientWidth),client:root.clientWidth,scroll:root.scrollWidth,labels:[...h.querySelectorAll('nav a,button,.brand')].filter(n=>n.checkVisibility()).map(n=>(${headerLabel.toString()})(n,h,root.clientWidth))};
     });
    })()`);
    for(const sample of samples){
     const row={width,gutter,...sample};results.push(row);
     check(row.client===width-gutter&&row.scroll<=row.client,'header room probe must use the usable width '+JSON.stringify(row));
     check(row.room>=16,'header must reserve at least 16px for wider fonts '+JSON.stringify(row));
     check(row.padding.length===3&&row.padding.every(value=>value>=4.9),'header buttons must keep their side padding where room permits '+JSON.stringify(row));
     check(row.labels.every(label=>label.whole&&!label.breaks.length),'header room must keep whole labels '+JSON.stringify(row));
    }
   }
  }
  return results;
 }finally{
  await writeFile(client.artifacts+'/header-room-metrics.json',JSON.stringify(results,null,2)+'\n');
  await client.evaluate('theme("dark")');await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}


export async function headerButtonPadding(client,{baseline=false}={}) {
 const results=[];
 try {
  await client.loaded('/repos?view=all','.repos');await client.evaluate('screen.reading');
  await classicScrollbar(client,17);
  for(const width of [360,390,430,1280])for(const palette of palettes) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))`);
   const metrics=await client.evaluate(`(()=>{
    const root=document.documentElement,header=document.querySelector('header');
    const buttons=[...header.querySelectorAll('#theme,#signout,#upstream-toggle')].map(node=>{
     const style=getComputedStyle(node),box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);
     const glyph=node.querySelector('svg'),ink=glyph?[glyph.getBoundingClientRect()]:[...range.getClientRects()].filter(r=>r.width&&r.height);
     return {id:node.id,glyph:!!glyph,paddingLeft:parseFloat(style.paddingLeft),paddingRight:parseFloat(style.paddingRight),left:Math.min(...ink.map(r=>r.left))-box.left-parseFloat(style.borderLeftWidth),right:box.right-Math.max(...ink.map(r=>r.right))-parseFloat(style.borderRightWidth),label:(${headerLabel.toString()})(node,header,root.clientWidth)};
    });
    return {client:root.clientWidth,scroll:root.scrollWidth,buttons};
   })()`);
   const row={width,palette,...metrics};results.push(row);
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/header-buttons-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
  }
  await writeFile(client.artifacts+'/header-button-metrics.json',JSON.stringify(results,null,2)+'\n');
  if(!baseline)for(const row of results) {
   check(row.scroll<=row.client,'header button padding must not cause page overflow '+JSON.stringify(row));
   check(row.buttons.length===3&&row.buttons.every(b=>b.paddingLeft>=(b.glyph?2.9:row.width<400?.9:4.9)&&b.paddingRight>=(b.glyph?2.9:row.width<400?.9:4.9)&&b.left>=(b.glyph?2.5:row.width<400?.5:4.5)&&b.right>=(b.glyph?2.5:row.width<400?.5:4.5)&&b.label.whole&&!b.label.breaks.length),'phone header buttons must keep padding around glyphs and whole text '+JSON.stringify(row));
  }
  return results;
 }finally{await client.evaluate('theme("dark")');await client.cdp('Emulation.clearDeviceMetricsOverride');}
}
