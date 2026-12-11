import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

// A nonzero measured gutter makes this independent of the host's scrollbar preference.
export async function classicScrollbar(client) {
 await client.cdp('DOM.enable');await client.cdp('CSS.enable');
 const {frameTree}=await client.cdp('Page.getFrameTree');
 const {styleSheetId}=await client.cdp('CSS.createStyleSheet',{frameId:frameTree.frame.id});
 await client.cdp('CSS.setStyleSheetText',{styleSheetId,text:'html { overflow-y: scroll !important; scrollbar-gutter: stable !important; } html::-webkit-scrollbar { width:15px; height:15px; }'});
 await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
}

export async function narrowViewport(client,{baseline=process.argv.includes('--baseline')}={}) {
 const results=[];
 for(const width of [320,400,768,1440])for(const [page,path,selector] of [['issues','/issues?view=all','.issues'],['status','/status','.server-facts'],['runs','/runs?view=all','.runs'],['repos','/repos?view=all','.repos'],['issue-detail','/issues/12154','.issue'],['run-detail','/runs/22222222','.run-identity']]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,selector);await client.evaluate('screen.reading');await classicScrollbar(client);
  for(const palette of ['auto','dark','light','mono','color']) {
   await client.evaluate(`theme(${JSON.stringify(palette)})`);await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
   const geometry=await client.evaluate(`(()=>{
    const root=document.documentElement,h=document.querySelector('header'),m=document.querySelector('main'),nav=h.querySelector('nav'),links=[...nav.querySelectorAll('a')],controls=[...h.querySelectorAll('button,input')].filter(n=>n.checkVisibility());
    const whole=n=>{const r=n.getBoundingClientRect();return r.left>=0&&r.right<=root.clientWidth+.5;};
    return {viewport:innerWidth,client:root.clientWidth,scroll:root.scrollWidth,body:document.body.getBoundingClientRect().width,headerWhole:whole(h),navWhole:links.every(whole),controlsWhole:controls.every(whole),topPadding:parseFloat(getComputedStyle(m).paddingTop),bottomPadding:parseFloat(getComputedStyle(m).paddingBottom),overflowX:getComputedStyle(root).overflowX,bodyOverflowX:getComputedStyle(document.body).overflowX,headerGap:getComputedStyle(h).columnGap};
   })()`);
   if(!baseline){
    check(geometry.viewport-geometry.client===15,'classic scrollbar must reserve 15px '+JSON.stringify({page,width,palette,geometry}));
    check(geometry.scroll<=geometry.client&&geometry.body<=geometry.client+.5,'page must fit the usable width with a classic scrollbar '+JSON.stringify({page,width,palette,geometry}));
    check(geometry.headerWhole&&geometry.navWhole&&geometry.controlsWhole,'header must fit the usable width with a classic scrollbar '+JSON.stringify({page,width,palette,geometry}));
    check(!['hidden','clip'].includes(geometry.overflowX)&&!['hidden','clip'].includes(geometry.bodyOverflowX),'page overflow must be solved without clipping');
    const typographic=['mono','color'].includes(palette);
    check(geometry.topPadding===(typographic?40:width<760?12:16)&&(!typographic||geometry.bottomPadding===72),'intentional theme room must stay unchanged '+JSON.stringify({page,width,palette,geometry}));
   }
   results.push({page,width,palette,...geometry});
   if([320,1440].includes(width)){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/R7-classic-${page}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));}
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
 await client.loaded('/issues','.issues');await client.evaluate('screen.reading');
 return results;
}
