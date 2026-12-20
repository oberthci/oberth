import {ruleLayout} from './rule-layout.mjs';
import {check} from './cdp.mjs';

const palettes=['dark','light'];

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
  for(const [path,selector] of [['/issues/42','.issue-head'],['/issues/42?tab=activity','.issue-event'],['/runs/22222222','.run-head h1'],['/status','.server-facts .page-fact']]) {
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
