import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {statusFacts} from './status-facts.mjs';

// A nonzero measured gutter makes this independent of the host's scrollbar preference.
export async function classicScrollbar(client,gutter=15) {
 await client.cdp('DOM.enable');await client.cdp('CSS.enable');
 const {frameTree}=await client.cdp('Page.getFrameTree');
 const {styleSheetId}=await client.cdp('CSS.createStyleSheet',{frameId:frameTree.frame.id});
 await client.cdp('CSS.setStyleSheetText',{styleSheetId,text:`html { overflow-y: scroll !important; scrollbar-gutter: stable !important; } html::-webkit-scrollbar { width:${gutter}px; height:${gutter}px; }`});
 await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
}

export async function narrowViewport(client,{baseline=process.argv.includes('--baseline')}={}) {
 const results=[];
 try {
  for(const width of [320,360,400,599,600,768,1180,1199,1200,1219,1220,1221,1440])for(const gutter of width===320||(width>=1180&&width<=1221)?[15,17]:[15])for(const [page,path,selector] of [['issues','/issues?view=all','.issues'],['status','/status','.server-facts'],['runs','/runs?view=all','.runs'],['repos','/repos?view=all','.repos'],['issue-detail','/issues/12154','.issue'],['run-detail','/runs/22222222','.run-identity']]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
   await client.loaded(path,selector);await client.evaluate('screen.reading');await classicScrollbar(client,gutter);
   for(const palette of ['auto','dark','light','mono','color']) {
    await client.evaluate(`theme(${JSON.stringify(palette)})`);await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
    const geometry=await client.evaluate(`(()=>{
     const root=document.documentElement,h=document.querySelector('header'),m=document.querySelector('main'),nav=h.querySelector('nav'),links=[...nav.querySelectorAll('a')],controls=[...h.querySelectorAll('button,input')].filter(n=>n.checkVisibility());
     const listRows=[...document.querySelectorAll('.issues a.row,.runs a.row,.repos a.row')].map(row=>({height:row.getBoundingClientRect().height,oneLine:[...row.children].filter(n=>n.checkVisibility()).every(n=>{const range=document.createRange();range.selectNodeContents(n);const rects=[...range.getClientRects()].filter(r=>r.width&&r.height);return rects.every(r=>Math.abs(r.top-rects[0].top)<8);})}));
     const whole=n=>{const r=n.getBoundingClientRect();return r.left>=0&&r.right<=root.clientWidth+.5;};
     return {listRows,viewport:innerWidth,client:root.clientWidth,scroll:root.scrollWidth,body:document.body.getBoundingClientRect().width,headerWhole:whole(h),navWhole:links.every(whole),controlsWhole:controls.every(whole),topPadding:parseFloat(getComputedStyle(m).paddingTop),bottomPadding:parseFloat(getComputedStyle(m).paddingBottom),overflowX:getComputedStyle(root).overflowX,bodyOverflowX:getComputedStyle(document.body).overflowX,headerGap:getComputedStyle(h).columnGap,headerPadding:getComputedStyle(h).paddingInline};
    })()`);
    if(!baseline){
     check(geometry.viewport-geometry.client===gutter,'classic scrollbar must reserve the requested gutter '+JSON.stringify({page,width,gutter,palette,geometry}));
     check(geometry.scroll<=geometry.client&&geometry.body<=geometry.client+.5,'page must fit the usable width with a classic scrollbar '+JSON.stringify({page,width,gutter,palette,geometry}));
     check(geometry.headerWhole&&geometry.navWhole&&geometry.controlsWhole,'header must fit the usable width with a classic scrollbar '+JSON.stringify({page,width,gutter,palette,geometry}));
     check(geometry.listRows.every(row=>row.height===37&&row.oneLine),'list rows must stay single-line '+JSON.stringify({page,width,gutter,palette,geometry}));
     check(!['hidden','clip'].includes(geometry.overflowX)&&!['hidden','clip'].includes(geometry.bodyOverflowX),'page overflow must be solved without clipping');
     if(width>=1220)check(geometry.headerGap==='18px'&&geometry.headerPadding==='18px','full desktop header spacing must stay unchanged '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(width===360)check(geometry.headerGap==='3px'&&geometry.headerPadding==='8px','360px must use the wider header spacing '+JSON.stringify({page,width,gutter,palette,geometry}));
     const typographic=['mono','color'].includes(palette);
     check(geometry.topPadding===(typographic?40:width<760?12:16)&&(!typographic||geometry.bottomPadding===72),'intentional theme room must stay unchanged '+JSON.stringify({page,width,gutter,palette,geometry}));
    }
    const facts=page==='status'?await statusFacts(client,{width,gutter,palette},{baseline}):undefined;
    results.push({page,width,gutter,palette,...geometry,...(facts?{facts}:{})});
    if(width===1200||(page==='status'&&[320,360,400,1221].includes(width))){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/R9-classic-${page}-${width}-${gutter}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   }
  }
  // Sign-in uses the same body floor, with the authenticated header hidden.
  await client.evaluate("document.querySelector('header').hidden=true;document.querySelector('main').hidden=true;document.querySelector('#signin').hidden=false;");
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:false});
  for(const palette of ['auto','dark','light','mono','color']) {
   await client.evaluate(`theme(${JSON.stringify(palette)})`);await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
   const geometry=await client.evaluate('({client:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth})');
   if(!baseline)check(geometry.client===305&&geometry.scroll<=geometry.client,'sign-in must fit the usable width '+JSON.stringify({palette,geometry}));
   results.push({page:'signin',width:320,palette,...geometry});
  }
  return results;
 } finally {
  await client.evaluate('theme("auto")');
  await client.cdp('Emulation.clearDeviceMetricsOverride');
  await client.loaded('/issues','.issues');await client.evaluate('screen.reading');
  const reset=await client.evaluate('({theme:document.documentElement.dataset.theme,saved:localStorage.getItem("oberth.theme"),width:innerWidth,nativeWidth:outerWidth})');
  check(reset.theme==='auto'&&reset.saved==='auto'&&reset.width===reset.nativeWidth,'narrow viewport must reset theme and device metrics '+JSON.stringify(reset));
  results.push({reset});
 }
}
