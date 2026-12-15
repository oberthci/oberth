import {ruleLayout} from './rule-layout.mjs';
import {assertFontSet} from './font-sets.mjs';
import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {statusFacts} from './status-facts.mjs';
import {headerLabel,renderedJumpPlaceholder,assertJumpListSizing} from './header-labels.mjs';
import {pageOverflow} from './page-overflow.mjs';

const pages=[['issues','/issues?view=all','.issues'],['status','/status','.server-facts'],['runs','/runs?view=all','.runs'],['repos','/repos?view=all','.repos'],['issue-detail','/issues/12154','.issue'],['run-detail','/runs/22222222','.run-identity']];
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

export async function narrowViewport(client,{baseline=process.argv.includes('--baseline')}={}) {
 const results=[],tracking=new Map(),started=performance.now();
 if(!baseline){await headerButtonPadding(client);await headerJumpLabels(client);await openJumpList(client);await headerPaintFit(client);}
 const countFixture=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const factFetch=fetch;
  window.fetch=async(path,options)=>{
   const response=await factFetch(path,options),url=new URL(path,location.href);
   if(location.pathname!=='/status'||!response.ok)return response;
   if(url.pathname!=='/api/repos'&&url.pathname!=='/api/runs/counts')return response;
   const body=await response.json();
   if(url.pathname==='/api/repos'&&url.searchParams.get('names_only')==='true'){
    body.repositories=Array.from({length:1234},(_,i)=>({repo:'source'+i%12+'/team/repo'+i}));
    body.upstreams=Array.from({length:12},(_,i)=>({name:'source'+i}));
   }
   if(url.pathname==='/api/runs/counts'&&url.searchParams.has('since'))Object.assign(body,{queued:0,running:0,passed:url.searchParams.has('latest')?0:4444,failed:1234,cancelled:0});
   return new Response(JSON.stringify(body),{status:response.status,headers:response.headers});
  };`});
 try {
  for(const {page,path,selector,width,gutter,palettes:variants} of groups.values()) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
   await client.loaded(path,selector);await client.evaluate('screen.reading');await classicScrollbar(client,gutter);
   // Exercise production-length releases and messages rather than the short example values.
   await client.evaluate(`document.querySelector('#server .ver').textContent='v0.30.100-rc.12';
    {
    const version=document.querySelector('.server-facts .page-fact .fact-value');
    if(version){version.textContent='v0.30.100-rc.12';version.title=version.textContent;}    }
`);
   if(!baseline)for(const palette of ['light','dark']){
    await client.evaluate(`theme(${JSON.stringify(palette)});dispatchEvent(new Event('resize'))`);
    await ruleLayout(client,{path,width,gutter,palette,release:'v0.30.100-rc.12',fixture:'release label and breakpoint edges'});
   }
   for(const palette of variants) {
    // Computed-style reads below synchronously resolve theme spacing; no paint is measured.
    await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const geometry=await client.evaluate(`(()=>{
     document.querySelector('#server .ver').textContent='v0.30.100-rc.12';
     const root=document.documentElement,h=document.querySelector('header'),m=document.querySelector('main'),nav=h.querySelector('nav'),links=[...nav.querySelectorAll('a')],controls=[...h.querySelectorAll('button,input')].filter(n=>n.checkVisibility());
     const listRows=[...document.querySelectorAll('.issues a.row,.runs a.row,.repos a.row')].map(row=>({height:row.getBoundingClientRect().height,oneLine:[...row.children].filter(n=>n.checkVisibility()).every(n=>{const range=document.createRange();range.selectNodeContents(n);const rects=[...range.getClientRects()].filter(r=>r.width&&r.height);return rects.every(r=>Math.abs(r.top-rects[0].top)<8);})}));
     const headerLabels=innerWidth<1000?[...h.querySelectorAll('nav a,button,.brand,#header-jump input')].filter(n=>n.checkVisibility()).map(n=>(${headerLabel.toString()})(n,h,root.clientWidth)):[];
     const headerTextWhole=headerLabels.every(label=>label.whole&&!label.breaks.length);
     const whole=n=>{const r=n.getBoundingClientRect();return r.left>=0&&r.right<=root.clientWidth+.5;};
     const jump=h.querySelector('.jump'),jumpRoom=jump?Math.max(0,jump.getBoundingClientRect().width-parseFloat(getComputedStyle(jump).minWidth)):0;
     const lastRight=Math.max(0,...[...h.children].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().right));
     const headerSpare=root.clientWidth-lastRight-parseFloat(getComputedStyle(h).paddingRight)+jumpRoom;
     const headerFreeRoom=(${headerRoom.toString()})(h,root.clientWidth);
     const navTracking=links.map(n=>parseFloat(getComputedStyle(n).letterSpacing)||0);
     return {brandSize:parseFloat(getComputedStyle(h.querySelector('.brand')).fontSize),controlCase:[...h.querySelectorAll('#theme,#signout,#upstream-toggle')].map(n=>getComputedStyle(n).textTransform),phoneOverflow:innerWidth<=360?(${pageOverflow.toString()})(document):[],headerSpare,headerFreeRoom,navTracking,headerLabels,headerTextWhole,version:document.querySelector('#server .ver').textContent,listRows,viewport:innerWidth,client:root.clientWidth,scroll:root.scrollWidth,body:document.body.getBoundingClientRect().width,headerWhole:whole(h),navWhole:links.every(whole),controlsWhole:controls.every(whole),topPadding:parseFloat(getComputedStyle(m).paddingTop),bottomPadding:parseFloat(getComputedStyle(m).paddingBottom),overflowX:getComputedStyle(root).overflowX,bodyOverflowX:getComputedStyle(document.body).overflowX,headerGap:getComputedStyle(h).columnGap,headerPadding:getComputedStyle(h).paddingInline};
    })()`);
    const fonts=page==='status'&&process.env.OBERTH_UI_FONT_SET?await assertFontSet(client,process.env.OBERTH_UI_FONT_SET):undefined;
    const facts=page==='status'?await statusFacts(client,{width,gutter,palette},{baseline}):undefined;
    if(page==='status')check(facts.find(f=>f.label==='Repositories')?.text.startsWith('1234')&&facts.find(f=>f.label==='Runs today')?.text==='5678, 1234 failed','Status fixture must exercise four-digit counts');
    if(!baseline){
     if(width<=360)check(!geometry.phoneOverflow.length,'every page must fit at phone widths without horizontal scrolling outside log terminals '+JSON.stringify({page,width,gutter,palette,overflow:geometry.phoneOverflow}));
     check(geometry.version==='v0.30.100-rc.12','viewport check must use the release label');
     check(geometry.viewport-geometry.client===gutter,'classic scrollbar must reserve the requested gutter '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(width>=1000&&width<1220)check(geometry.headerGap==='8px'&&geometry.headerPadding==='12px','compact desktop header spacing must stay unchanged '+JSON.stringify({page,width,gutter,palette,geometry}));
     check(!['hidden','clip'].includes(geometry.overflowX)&&!['hidden','clip'].includes(geometry.bodyOverflowX),'page overflow must be solved without clipping');
     if(width>=1220&&width<1300)check(geometry.headerGap==='8px'&&geometry.headerPadding==='12px','release header must keep compact spacing '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(width>=1300)check(geometry.headerGap==='18px'&&geometry.headerPadding==='18px','full desktop header spacing must stay unchanged '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(width>=1300)check(geometry.headerSpare>=24,'full desktop header must keep at least 24px spare '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(page==='repos'&&[1300,1301].includes(width)){
      const previous=tracking.get([page,gutter,palette].join('/'));
      check(previous?.width===width-1&&geometry.navTracking.every((value,index)=>Math.abs(value-previous.values[index])<=.02),'desktop nav tracking must stay continuous at 1300px '+JSON.stringify({page,width,gutter,palette,previous,geometry}));
     }
     if(width===320)check(geometry.headerGap==='1px'&&geometry.headerPadding==='4px','320px must keep compact header spacing '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(width===360)check(geometry.headerGap==='3px'&&geometry.headerPadding==='8px','360px must use the wider header spacing '+JSON.stringify({page,width,gutter,palette,geometry}));
     if(width<400)check(geometry.brandSize===13,'phone header must retain readable brand '+JSON.stringify({width,palette,geometry}));
     if(page==='run-detail')check(geometry.topPadding===(width<700?12:18)&&geometry.bottomPadding===geometry.topPadding,'design A page frame differs '+JSON.stringify({page,width,gutter,palette,geometry}));
     else check(geometry.topPadding===(width<760?12:16),'intentional theme room must stay unchanged '+JSON.stringify({page,width,gutter,palette,geometry}));
    }
    tracking.set([page,gutter,palette].join('/'),{width,values:geometry.navTracking});
    results.push({page,width,gutter,palette,...geometry,...(facts?{facts}:{}),...(fonts?{fonts}:{})});
    if((width===1220&&gutter===17&&palette==='dark')||(page==='status'&&[320,600].includes(width)&&gutter===17&&palette==='light')||(page==='repos'&&width===999&&gutter===17&&palette==='light')){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/R10-classic-${page}-${width}-${gutter}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   }
  }
  if(!baseline){
   for(const geometry of results)if(geometry.width>=700)check(geometry.headerFreeRoom>=16,'header must reserve at least 16px for wider fonts '+JSON.stringify(geometry));
   await headerRoomSweep(client);
  }
  // Sign-in uses the same body floor, with the authenticated header hidden.
  await classicScrollbar(client,15);
  await client.evaluate("document.querySelector('header').hidden=true;document.querySelector('main').hidden=true;document.querySelector('#signin').hidden=false;");
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:false});
  for(const palette of ['dark','light']) {
   await client.evaluate(`theme(${JSON.stringify(palette)})`);await client.evaluate('new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))');
   const geometry=await client.evaluate('({client:document.documentElement.clientWidth,scroll:document.documentElement.scrollWidth})');
   if(!baseline)check(geometry.client===305&&geometry.scroll<=geometry.client,'sign-in must fit the usable width '+JSON.stringify({palette,geometry}));
   results.push({page:'signin',width:320,palette,...geometry});
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:countFixture.identifier});
  await client.evaluate('theme("dark")');
  await client.cdp('Emulation.clearDeviceMetricsOverride');
  await client.loaded('/issues','.issues');await client.evaluate('screen.reading');
  const reset=await client.evaluate('({theme:document.documentElement.dataset.theme,saved:localStorage.getItem("oberth.theme"),width:innerWidth,nativeWidth:outerWidth})');
  check(reset.theme==='dark'&&reset.saved==='dark'&&reset.width===reset.nativeWidth,'narrow viewport must reset theme and device metrics '+JSON.stringify(reset));
  results.push({reset});
  step('UI narrow-viewport: '+((performance.now()-started)/1000).toFixed(2)+'s ('+viewportCases.length+' cases)');
 }
}

export async function headerJumpLabels(client) {
 const results=[];
 try {
  for(const [page,path,selector] of pages)for(const gutter of [15,17]) {
   await client.loaded(path,selector);await client.evaluate('screen.reading');await classicScrollbar(client,gutter);
   if(!results.length)await assertJumpListSizing(client);
   for(const palette of palettes) {
    await client.evaluate(`theme(${JSON.stringify(palette)})`);
    // Change the width on the mounted input: this also pins the resize path.
    for(const width of [1440,1000,700,375,320,360,1100,1299,1300,1301]) {
     await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
     await client.evaluate('document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))');
     const hint=page.startsWith('issue')?'Jump or search':page.startsWith('run')?'Jump to a repository, branch or run':'Jump to a repository';
     const middle=page.startsWith('issue')?'Search':page.startsWith('run')?'Jump to a run':'Jump to a repo';
     const measured=await renderedJumpPlaceholder(client,hint,middle);
     const expected=measured.fullWidth<=measured.content?hint:measured.middleWidth<=measured.content?middle:measured.shortWidth<=measured.content?'Jump':'';
     const result={page,viewportWidth:width,gutter,palette,expected,...measured};results.push(result);
     if(measured.width>measured.renderedWidth||measured.text!==expected)await writeFile(client.artifacts+'/header-jump-failure.json',JSON.stringify(result,null,2)+'\n');
     if(width===320)check(measured.text==='Jump','320px jump hint must stay visible '+JSON.stringify(result));
     check((!measured.text||measured.width<=measured.renderedWidth)&&measured.text===expected,'jump placeholder must fit as whole words '+JSON.stringify(result));
     check(measured.aria===(page.startsWith('issue')?'Jump to a view, milestone, repository, label or issue':hint),'jump accessible label changed '+JSON.stringify(result));
    }
   }
  }
  await writeFile(client.artifacts+'/header-jump-metrics.json',JSON.stringify(results,null,2)+'\n');
  return results;
 } finally {
  await client.evaluate('theme("dark")');await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

export async function openJumpList(client) {
 const results=[];
 try {
  for(const gutter of [15,17]) {
   for(const path of gutter===15?['/issues?view=all','/runs?view=all']:['/issues?view=all']) {
    await client.loaded(path,path.startsWith('/runs')?'.runs':'.issues');await client.evaluate('screen.reading');await classicScrollbar(client,gutter);
    for(const palette of palettes) {
     await client.evaluate(`theme(${JSON.stringify(palette)})`);
     for(const width of path.startsWith('/runs')?[360]:[375,320,360,700,759,760,1000,1299,1300,1301,1440])for(const query of path.startsWith('/runs')?['flaky']:['flaky','42']) {
      await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
      await client.evaluate(`(()=>{const input=document.querySelector('#header-jump input');input.value='';input.focus();})()`);
      await client.cdp('Input.insertText',{text:query});
      const measured=await client.evaluate(`new Promise(resolve=>requestAnimationFrame(()=>{
       const root=document.documentElement,list=document.querySelector('#jump-list'),input=document.querySelector('#header-jump input'),box=list.getBoundingClientRect(),field=input.getBoundingClientRect(),header=document.querySelector('header');
       const fractionalEdges=innerWidth===360&&root.clientWidth===345?[...document.querySelectorAll('body *')].filter(n=>n.checkVisibility()).map(n=>{const b=n.getBoundingClientRect();return {name:n.id||(typeof n.className==='string'?n.className:n.className.baseVal)||n.tagName,left:b.left,right:b.right,width:b.width,inHeader:n!==header&&header.contains(n)};}).filter(n=>n.width>0):[];
       const headerRight=header.getBoundingClientRect().right-parseFloat(getComputedStyle(header).paddingRight);
       resolve({fractionalEdges,headerRight,open:!list.hidden,client:root.clientWidth,scroll:root.scrollWidth,left:box.left,right:box.right,top:box.top,bottom:box.bottom,fieldBottom:field.bottom,listWidth:list.clientWidth,listScroll:list.scrollWidth,options:[...list.children].map(row=>({width:row.clientWidth,scroll:row.scrollWidth,height:row.getBoundingClientRect().height})),expanded:input.getAttribute('aria-expanded'),selected:input.getAttribute('aria-activedescendant'),focused:document.activeElement===input});
      }))`);
      const result={path,width,gutter,palette,query,...measured};results.push(result);
      await writeFile(client.artifacts+'/open-jump-metrics.json',JSON.stringify(results,null,2)+'\n');
      check(result.open&&result.expanded==='true'&&result.selected==='jump-option-0'&&result.focused,'jump list must open with keyboard focus '+JSON.stringify(result));
      check(result.client===width-gutter&&result.scroll<=result.client&&result.left>=0&&result.right<=result.client&&result.listScroll<=result.listWidth&&result.options.every(row=>row.scroll<=row.width),'open jump list must fit the usable width '+JSON.stringify(result));
      if(result.fractionalEdges.length){
       check(result.fractionalEdges.every(n=>n.left>=0&&n.right<=result.client),'phone fractional edges must fit the usable width '+JSON.stringify(result));
       check(result.fractionalEdges.filter(n=>n.inHeader).every(n=>n.right<=result.headerRight),'phone header fractional edges must fit its padding '+JSON.stringify(result));
      }
      check(result.top>=result.fieldBottom&&result.top<=result.fieldBottom+16&&result.bottom<=800,'jump list must stay below its field and in view '+JSON.stringify(result));
      if(width===320&&palette==='dark'&&query==='42'){
       const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/open-jump-'+gutter+'.png',Buffer.from(shot.data,'base64'));
      }
      await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape'});
      check(await client.evaluate("document.querySelector('#jump-list').hidden&&document.querySelector('#header-jump input').getAttribute('aria-expanded')==='false'"),'Escape must close the jump list');
     }
    }
   }
  }
  return results;
 } finally {
  await client.evaluate('theme("dark")');await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}


// Include reclaimable Jump width and its auto margin, not just trailing space.
export function headerRoom(header,clientWidth) {
 const jump=header.querySelector('.jump'),style=getComputedStyle(header);
 const last=Math.max(0,...[...header.children].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().right));
 const jumpStyle=jump?getComputedStyle(jump):null;
 return clientWidth-last-parseFloat(style.paddingRight)+(jump?Math.max(0,jump.getBoundingClientRect().width-parseFloat(jumpStyle.minWidth))+(parseFloat(jumpStyle.marginLeft)||0):0);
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
      return {palette,padding:[...h.querySelectorAll('#theme,#signout,#upstream-toggle')].map(n=>parseFloat(getComputedStyle(n).paddingLeft)),room:(${headerRoom.toString()})(h,root.clientWidth),client:root.clientWidth,scroll:root.scrollWidth,labels:[...h.querySelectorAll('nav a,button,.brand,#header-jump input')].filter(n=>n.checkVisibility()).map(n=>(${headerLabel.toString()})(n,h,root.clientWidth))};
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


// A rendered page can introduce the classic scrollbar after the header mounts.
export async function headerPaintFit(client) {
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:420,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues/42','.issue h1');await client.evaluate('screen.reading');
  await client.evaluate('theme("dark");document.fonts.ready');await classicScrollbar(client,15);
  const result=await client.evaluate(`(async()=>{
   const root=document.documentElement,input=document.querySelector('#header-jump input');
   root.style.setProperty('overflow-y','auto','important');root.style.setProperty('scrollbar-gutter','auto','important');
   main.replaceChildren();fitHeaderJump();
   const before={client:root.clientWidth,text:input.placeholder,hint:input.dataset.hint};
   await redraw({dirty:true,urgent:true,controller:new AbortController(),read:async()=>{const spacer=h('div');spacer.style.height='2000px';main.replaceChildren(spacer);}},false);
   return {before,client:root.clientWidth,label:(${headerLabel.toString()})(input,document.querySelector('header'),root.clientWidth)};
  })()`);
  await writeFile(client.artifacts+'/header-paint-fit.json',JSON.stringify(result,null,2)+'\n');
  check(result.before.client===420&&result.before.text===result.before.hint&&result.client===405,'header paint fixture must introduce a 15px scrollbar '+JSON.stringify(result));
  check(result.label.whole&&!result.label.clipped,'header placeholder must refit before the painted read returns '+JSON.stringify(result));
 }finally{await client.evaluate('theme("dark")');await client.cdp('Emulation.clearDeviceMetricsOverride');}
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
     const ink=[...range.getClientRects()].filter(r=>r.width&&r.height);
     return {id:node.id,paddingLeft:parseFloat(style.paddingLeft),paddingRight:parseFloat(style.paddingRight),left:Math.min(...ink.map(r=>r.left))-box.left-parseFloat(style.borderLeftWidth),right:box.right-Math.max(...ink.map(r=>r.right))-parseFloat(style.borderRightWidth),label:(${headerLabel.toString()})(node,header,root.clientWidth)};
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
   check(row.buttons.length===3&&row.buttons.every(b=>b.paddingLeft>=4.9&&b.paddingRight>=4.9&&b.left>=4.5&&b.right>=4.5&&b.label.whole&&!b.label.breaks.length),'phone header buttons must keep normal padding around whole text '+JSON.stringify(row));
  }
  return results;
 }finally{await client.evaluate('theme("dark")');await client.cdp('Emulation.clearDeviceMetricsOverride');}
}
