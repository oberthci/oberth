import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

export async function captures(client){
 const {cdp,evaluate,loaded,events,origin}=client,shots=client.artifacts;
const results=[];
 let runRowHeight;
 for(const width of [360,1280]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  for(const theme of ['light','dark','mono','color']){
   await cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme==='light'?'light':'dark'},{name:'prefers-reduced-motion',value:'reduce'}]});
   for(const [page,path,selector] of [['runs','/runs?view=all','.runs a.row'],['run','/runs/22222222?view=all','.steps a.row'],['issues','/issues?view=all','.issues a.row'],['issue','/issues/42','.issue h1']]){
    await loaded(path,selector);
    await evaluate(`document.getAnimations().forEach(animation=>animation.cancel());document.documentElement.dataset.theme=${JSON.stringify(theme)};`);
    const metrics=await evaluate(`({width:innerWidth,scroll:document.documentElement.scrollWidth,errors:document.querySelector('#notice').textContent,rows:document.querySelectorAll(${JSON.stringify(selector)}).length,secret:document.querySelectorAll('.secret').length,steps:Array.from(document.querySelectorAll('.steps .row')).map(node=>node.dataset.key),reason:Array.from(document.querySelectorAll('.message')).find(node=>node.textContent.length===40)?(()=>{const node=Array.from(document.querySelectorAll('.message')).find(node=>node.textContent.length===40);const range=document.createRange();range.selectNodeContents(node);return {length:node.textContent.length,height:range.getBoundingClientRect().height,lineHeight:getComputedStyle(node).lineHeight,width:range.getBoundingClientRect().width}})():null})`);
    check(metrics.width===width && metrics.scroll<=width,'horizontal overflow '+JSON.stringify(metrics));
    check(!metrics.errors,'page error '+metrics.errors);
    if(page==='run'){check(metrics.secret===1,'missing secret tag');check(metrics.steps.join(',')==='z-checkout,y-build,x-test,w-publish','plan order changed');}
    // One line per step, every row as high as a run row (37px); a long name is cut with an
    // ellipsis and keeps its whole text as the title; the chosen step keeps its accent bar.
    if(page==='run'){
     metrics.stepRows=await evaluate(`Array.from(document.querySelectorAll('.steps .row')).map(row=>{const name=row.querySelector('.step-name'),style=getComputedStyle(name),bottom=node=>{const range=document.createRange();range.selectNodeContents(node);return range.getBoundingClientRect().bottom;};return {level:[row.querySelector('.state').lastChild,name.firstChild,row.querySelector('.duration').firstChild].filter(node=>node&&node.textContent.trim()).map(bottom),height:row.getBoundingClientRect().height,text:name.textContent,title:name.title,cut:name.scrollWidth>name.clientWidth&&style.textOverflow==='ellipsis',current:row.getAttribute('aria-current'),bar:getComputedStyle(row).borderLeftColor!=='rgba(0, 0, 0, 0)'};})`);
     const long=metrics.stepRows.find(row=>row.text==='install-release-support-and-golangci-lint');
     check(metrics.stepRows.every(row=>Math.abs(row.height-37)<0.5)&&long&&long.title===long.text&&metrics.stepRows.filter(row=>row.cut).length===(width===360?1:0)&&metrics.stepRows.every(row=>Math.max(...row.level)-Math.min(...row.level)<1),'step rows not one 37px line each, or the long name not cut with its title '+JSON.stringify({width,theme,rows:metrics.stepRows}));
     check(metrics.stepRows.filter(row=>row.current==='step').length===1&&metrics.stepRows.find(row=>row.current==='step').text==='test'&&metrics.stepRows.every(row=>row.bar===(row.current==='step')),'the failed step is not the chosen one '+JSON.stringify(metrics.stepRows));
    }
    if(page==='runs'&&width===360){check(metrics.reason&&metrics.reason.height<=parseFloat(metrics.reason.lineHeight),'40-character reason wrapped '+JSON.stringify(metrics));}
    metrics.rowHeights=await evaluate(`Array.from(document.querySelectorAll('.runs a.row')).map(row=>{const style=getComputedStyle(row),height=row.getBoundingClientRect().height;const lineHeight=parseFloat(style.lineHeight);return {height,lineHeight,content:height-parseFloat(style.paddingTop)-parseFloat(style.paddingBottom)-parseFloat(style.borderBottomWidth)-parseFloat(style.borderTopWidth),when:Array.from(row.querySelector('.when').children).map(node=>node.textContent).join('|'),title:row.querySelector('.when').title,message:Boolean(row.querySelector('.message').textContent),cells:Array.from(row.children).filter(cell=>!cell.matches('.state')&&cell.checkVisibility()).map(cell=>{const walker=document.createTreeWalker(cell,NodeFilter.SHOW_TEXT,{acceptNode:node=>node.textContent.trim()&&node.parentElement.checkVisibility()?NodeFilter.FILTER_ACCEPT:NodeFilter.FILTER_SKIP}),text=walker.nextNode(),range=document.createRange();if(text)range.selectNodeContents(text);const box=text?range.getBoundingClientRect():{bottom:0,height:0},all=document.createRange();all.selectNodeContents(cell);return {name:cell.className,size:getComputedStyle(cell).fontSize,bottom:box.bottom,height:all.getBoundingClientRect().height,cut:cell.scrollWidth>cell.clientWidth+0.5};})};})`);
    // One line per run on a wide screen, every visible cell at one size on one baseline;
    // narrow screens hide lower-priority names and dates.
    if(page==='runs')check(metrics.rowHeights.some(row=>row.message)&&metrics.rowHeights.some(row=>!row.message),'run-list fixture must mix empty and specific reasons');
    if(page==='runs')for(const row of metrics.rowHeights){
     check(Math.abs(row.height-37)<0.5&&Math.abs(row.height-metrics.rowHeights[0].height)<0.5,'run rows are not uniform 37px lines '+JSON.stringify({width,...row}));
     const first=row.cells.filter(cell=>cell.bottom>0);
     check(row.cells.every(cell=>cell.size===row.cells[0].size&&cell.height<=row.lineHeight+0.5)&&first.every(cell=>Math.abs(cell.bottom-first[0].bottom)<1),'run cells differ in size or baseline '+JSON.stringify({width,...row}));
     if(width===1280)check(row.cells.every(cell=>!cell.cut),'example run cell cut at 1280 '+JSON.stringify(row.cells));
     check(!/AM|PM|0m \d+s|\d{3}m/.test(row.when),'long time form '+row.when);
    }
    if(page==='runs')check(JSON.stringify(metrics.rowHeights.map(row=>row.when))===JSON.stringify(['6h 22m ago|48s','6h 22m ago|48s','6h 22m ago|6h 22m','queued |6h 22m ago']),'run-list finish, start or queue time changed '+JSON.stringify(metrics.rowHeights.map(row=>row.when)));
    if(page==='runs'){
     metrics.columns=await evaluate(`({heading:getComputedStyle(document.querySelector('.runs .head')).display,positions:Array.from(document.querySelectorAll('.runs a.row')).map(row=>['state','repo','ref','when','message'].map(name=>row.querySelector('.'+name).getBoundingClientRect().left))})`);
     if(width===360)check(metrics.columns.heading==='none','narrow heading visible');
     else check(metrics.columns.positions.every(row=>row.every((left,index)=>Math.abs(left-metrics.columns.positions[0][index])<0.5)),'run columns are misaligned');
     metrics.pieces=await evaluate(`({side:getComputedStyle(document.querySelector('.run-side')).display,views:document.querySelectorAll('[aria-label="Run views"] .ltab').length,repos:[...document.querySelectorAll('.run-side .ms-row')].map(row=>row.title),title:!!document.querySelector('main > h1'),selects:document.querySelectorAll('main select:not(.tab-more)').length,more:document.querySelectorAll('.lens-tabs .tab-more').length})`);
     check(metrics.pieces.views===5&&metrics.pieces.repos.length===4&&!metrics.pieces.title&&metrics.pieces.selects===0&&metrics.pieces.more===1,'run workspace pieces missing '+JSON.stringify(metrics.pieces));
    }
    if(page==='run'){
     metrics.runPieces=await evaluate(`(async()=>{for(let i=0;i<100&&!document.querySelector('.terminal .gutter')?.textContent;i++)await new Promise(resolve=>setTimeout(resolve,20));const gutter=document.querySelector('.terminal .gutter'),pre=document.querySelector('.terminal > pre');return {head:document.querySelector('[aria-label="Step views"] .ltab.all').textContent,failed:document.querySelector('.run-head .failed-step')?.textContent,container:document.querySelector('.log .toolbar label')?.firstChild.textContent,select:Boolean(document.querySelector('.log .toolbar label select')),gutter:gutter.textContent,gutterLine:getComputedStyle(gutter).lineHeight,preLine:getComputedStyle(pre).lineHeight,gutterTop:gutter.getBoundingClientRect().top,preTop:pre.getBoundingClientRect().top,selectable:getComputedStyle(gutter).userSelect};})()`);
     check(metrics.runPieces.head==='All steps4'&&metrics.runPieces.failed==='test'&&metrics.runPieces.container==='Attempt'&&metrics.runPieces.select,'run page pieces missing '+JSON.stringify(metrics.runPieces));
     check(metrics.runPieces.gutter==='1\n2\n3\n4\n'&&metrics.runPieces.gutterLine===metrics.runPieces.preLine&&Math.abs(metrics.runPieces.gutterTop-metrics.runPieces.preTop)<0.5&&metrics.runPieces.selectable==='none','line numbers misaligned or selectable '+JSON.stringify(metrics.runPieces));
    }
    // The issue workspace: eight counted chips, search, a pager above and below, and the run list's rows: one
    // line of the run row's height at every width. Titles yield to the complete reason; otherwise only #65 is
    // cut, and it keeps its whole text as its title.
    if(page==='runs')runRowHeight=metrics.rowHeights[0].height;
    if(page==='issues'){
     metrics.issues=await evaluate(`({chips:document.querySelectorAll('.ltab b').length,pages:Array.from(document.querySelectorAll('.pages .position')).map(node=>node.textContent),search:Boolean(document.querySelector('#header-jump input')),rows:Array.from(document.querySelectorAll('.issues a.row')).map(row=>{const style=getComputedStyle(row),title=row.querySelector('.title'),reason=row.querySelector('.issue-reason,.blocked-reason');return {key:row.dataset.key,reason:reason?.textContent,reasonWhole:(()=>{if(!reason?.checkVisibility())return true;const r=reason.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(reason);return [...range.getClientRects()].filter(b=>b.width).every(b=>b.left>=r.left-.5&&b.right<=r.right+.5);})(),height:row.getBoundingClientRect().height,lines:Math.max(...Array.from(row.children).filter(cell=>cell.checkVisibility()).map(cell=>{const range=document.createRange();range.selectNodeContents(cell);return range.getBoundingClientRect().height/parseFloat(style.lineHeight);})),cut:title.scrollWidth>title.clientWidth,whole:title.title===title.textContent};})})`);
     check(metrics.issues.chips===8&&JSON.stringify(metrics.issues.pages)==='["1-50 of 64"]'&&metrics.issues.search,'issue workspace pieces missing '+JSON.stringify(metrics.issues));
     const wrong=metrics.issues.rows.filter(row=>!row.whole||!row.reasonWhole||(Math.abs(row.height-runRowHeight)>=0.5||row.lines>1.02));
     check(!wrong.length,'issue rows are not the run list rows '+JSON.stringify({width,runRowHeight,wrong}));
     if(width===1280)check(JSON.stringify(metrics.issues.rows.filter(row=>row.cut&&!row.reason).map(row=>row.key))==='["65"]','only the long title is cut '+JSON.stringify(metrics.issues.rows.filter(row=>row.cut&&!row.reason)));
    }
    if(page==='issue'){
     metrics.issue=await evaluate(`({back:document.querySelector('main > a.back')?.getAttribute('href'),facts:document.querySelector('[aria-label="This issue"]').textContent,agent:document.querySelector('.issue-fields [title="Agent"]')?.textContent,agents:document.querySelectorAll('.issue .holder').length,tab:document.querySelector('.ltab[aria-current="page"]').textContent})`);
     check(metrics.issue.back==='/issues?upstreams=*'&&metrics.issue.facts.includes('Working')&&metrics.issue.agent.includes('editor')&&metrics.issue.agents===1&&metrics.issue.tab.startsWith('Description'),'issue page pieces missing '+JSON.stringify(metrics.issue));
    }
    metrics.fonts=await evaluate(`({body:getComputedStyle(document.body).fontFamily,log:document.querySelector('.terminal > pre')?getComputedStyle(document.querySelector('.terminal > pre')).fontFamily:null})`);
    if(theme==='light'||theme==='dark'){
     // The default design is monospace throughout: every element that carries text, and every control.
     metrics.fonts.text=await evaluate(`Array.from(new Set(Array.from(document.querySelectorAll('body *')).filter(node=>node.matches('button,select,input,option')||Array.from(node.childNodes).some(child=>child.nodeType===3&&child.textContent.trim())).map(node=>getComputedStyle(node).fontFamily)))`);
     check(metrics.fonts.body.includes('monospace')&&!metrics.fonts.body.includes('system-ui')&&metrics.fonts.text.length&&metrics.fonts.text.every(family=>family.includes('monospace')&&!/system-ui|sans-serif/.test(family)),'default design is not monospace throughout '+JSON.stringify(metrics.fonts));
    } else check(metrics.fonts.body.includes('system-ui')&&(page!=='run'||Boolean(metrics.fonts.log?.includes('monospace'))),'font scope is wrong');
    metrics.textCharacters=await evaluate(`Array.from(new Set(Array.from(document.body.textContent).filter(character=>character.codePointAt(0)>127&&!['·','×','—'].includes(character))))`);
    check(!metrics.textCharacters.length,'unlisted page character '+JSON.stringify(metrics.textCharacters));
    metrics.marks=await evaluate(`Array.from(document.querySelectorAll('a.row .state > .mark,a.row .state > .status-info')).map(mark=>{const style=getComputedStyle(mark),box=mark.getBoundingClientRect();return {info:mark.classList.contains('status-info'),text:mark.textContent,width:box.width,height:box.height,radius:style.borderRadius,border:style.borderTopStyle};})`);
    check(metrics.marks.length===({runs:4,run:4,issues:50,issue:1})[page]&&metrics.marks.every(mark=>!mark.text&&mark.width===(mark.info?12:7)&&mark.height===(mark.info?12:7)&&mark.radius===(mark.info&&['mono','color'].includes(theme)?'0px':'50%')&&mark.border==='solid'),'status marks/help controls missing '+JSON.stringify({page,width,theme,marks:metrics.marks}));
    if(page==='run'){
     metrics.identifiers=await evaluate(`({text:document.querySelector('.identity').textContent,started:document.querySelector('.run-meta time').textContent,run:document.querySelector('.identity [title="Run ID"]').textContent,commit:document.querySelector('.identity [title="Commit ID"]').textContent,height:document.querySelector('.identity').getBoundingClientRect().height,lineHeight:parseFloat(getComputedStyle(document.querySelector('.identity')).lineHeight),detail:Array.from(document.querySelectorAll('main>section details pre')).map(node=>node.textContent).join('\\n'),times:[...document.querySelectorAll('.run-meta time')].map(node=>({text:node.textContent,title:node.title})),right:document.querySelector('.identity').lastElementChild.getBoundingClientRect().right,container:document.querySelector('.identity').getBoundingClientRect().right})`);
     check(metrics.identifiers.run==='run 22222222'&&metrics.identifiers.commit==='commit 1234567890ab'&&metrics.identifiers.text==='run 22222222 · commit 1234567890ab'&&metrics.identifiers.started==='6h 22m ago'&&metrics.identifiers.height<=metrics.identifiers.lineHeight+0.5&&metrics.identifiers.right<=metrics.identifiers.container+0.5,'identifier header wrapped or wrong '+JSON.stringify(metrics.identifiers));
     check(metrics.identifiers.detail.includes('Run ID: 22222222222222222222222222222222')&&metrics.identifiers.detail.includes('Object ID: 1234567890abcdef1234567890abcdef12345678')&&metrics.identifiers.detail.includes('Commit ID: 1234567890abcdef1234567890abcdef12345678')&&metrics.identifiers.times.length===4&&metrics.identifiers.times.every(t=>t.text.endsWith('ago')&&t.title.includes('GMT+0100')),'full identifiers/timestamp missing from Detail');
     metrics.origin=await evaluate(`(()=>{const node=[...document.querySelectorAll('.run-fact')].find(row=>row.firstElementChild.textContent==='Trigger')?.lastElementChild;return node&&{text:node.textContent,elements:node.childElementCount,height:node.getBoundingClientRect().height,lineHeight:parseFloat(getComputedStyle(node).lineHeight)};})()`);
     check(metrics.origin&&metrics.origin.text==='branch · by worker'&&metrics.origin.elements===0&&metrics.origin.height<=metrics.origin.lineHeight+0.5,'run origin line missing, wrapped or not plain text '+JSON.stringify(metrics.origin));
    }
    const clip=await evaluate(`({x:0,y:0,width:innerWidth,height:Math.max(innerHeight,document.documentElement.scrollHeight),scale:1})`);
    const capture=await cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip});
    await writeFile(`${shots}/${page}-${width}-${theme}.png`,Buffer.from(capture.data,'base64'));
    results.push({page,width,theme,...metrics});
   }
  }
 }
 await cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'light'},{name:'prefers-reduced-motion',value:'reduce'}]});
 for(const [page,path,selector]of [['repositories','/repos','.repos a.row'],['issues','/issues?view=all','.issues a.row'],['issue','/issues/42','.issue h1'],['status','/status','.server-facts']]){
  await loaded(path,selector);await evaluate(`document.documentElement.dataset.theme='light';document.getAnimations().forEach(animation=>animation.cancel());`);
  const clip=await evaluate(`({x:0,y:0,width:innerWidth,height:Math.max(innerHeight,document.documentElement.scrollHeight),scale:1})`);
    const capture=await cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip});
  await writeFile(`${shots}/${page}-1280-light.png`,Buffer.from(capture.data,'base64'));
  const metrics=await evaluate(`({width:innerWidth,scroll:document.documentElement.scrollWidth,text:document.querySelector('main').textContent,errors:document.querySelector('#notice').textContent})`);
  check(metrics.scroll<=1280&&!metrics.errors,'extra screen overflow or error '+page);results.push({page,theme:'light',...metrics});
  metrics.current=await evaluate(`Array.from(document.querySelectorAll('nav a[aria-current="page"]')).map(link=>link.pathname)`);
  check(JSON.stringify(metrics.current)===JSON.stringify(['/'+new URL(path,origin).pathname.split('/')[1]]),'current tab not marked '+JSON.stringify(metrics.current));
  if(page==='status'){metrics.facts=await evaluate(`Array.from(document.querySelectorAll('.server-facts .row')).map(row=>row.textContent)`);check(metrics.facts.length===4&&metrics.facts.includes('Version1')&&metrics.facts.includes('Runs today4, 1 failed'),'server overview facts missing '+JSON.stringify(metrics.facts));}
 }
 const formats=await evaluate(`({durations:[0,48,59,60,372,3599,3600,22920].map(seconds=>duration('1970-01-01T00:00:00Z',new Date(seconds*1000).toISOString())),today:time('2026-11-16T14:00:00Z').textContent,older:time('2026-11-15T14:00:00Z').textContent,fullTimestamp:fullTime('2026-11-16T14:00:00.123456789Z')})`);
 check(JSON.stringify(formats.durations)===JSON.stringify(['0s','48s','59s','1m 0s','6m 12s','59m 59s','1h 0m','6h 22m'])&&formats.today==='6h 22m ago'&&formats.older==='1d ago'&&formats.fullTimestamp.includes('Nov 16 2026 15:00:00')&&formats.fullTimestamp.includes('GMT+0100'),'time formats failed '+JSON.stringify(formats));
 await cdp('Emulation.setDeviceMetricsOverride',{width:760,height:900,deviceScaleFactor:1,mobile:false});
 await loaded('/runs','.runs a.row');
 const intermediate=await evaluate(`({width:innerWidth,scroll:document.documentElement.scrollWidth,columns:getComputedStyle(document.querySelector('.runs')).gridTemplateColumns.split(' ').length,heading:getComputedStyle(document.querySelector('.runs .head')).display,messageRow:Array.from(document.querySelectorAll('.runs a.row')).every(row=>row.querySelector('.message').getBoundingClientRect().top>=row.getBoundingClientRect().top+parseFloat(getComputedStyle(row).lineHeight)),heights:Array.from(document.querySelectorAll('.runs a.row')).map(row=>row.getBoundingClientRect().height),reason:Array.from(document.querySelectorAll('.runs a.row .message')).every(node=>node.textContent.length>40||node.scrollWidth<=node.clientWidth)})`);
 check(intermediate.columns===3&&intermediate.heading!=='none'&&!intermediate.messageRow&&intermediate.scroll<=760&&intermediate.heights.every(height=>height===intermediate.heights[0])&&intermediate.reason,'tablet rows overflowed, wrapped or cut a reason '+JSON.stringify(intermediate));
 await loaded('/runs/22222222','.steps a.row');
 const rerun=await evaluate(`(async()=>{
  const original=window.fetch,calls=[];
  window.fetch=(path,options)=>{if(path==='/mcp'&&JSON.parse(options.body).params.name==='run_rerun')calls.push(JSON.parse(options.body).params);return original(path,options);};
  const changed=new Promise(resolve=>{const observer=new MutationObserver(()=>{if(document.querySelector('.identity [title="Run ID"]')?.textContent==='run 55555555'){observer.disconnect();resolve();}});observer.observe(document.querySelector('main'),{childList:true,subtree:true});});
  try{Array.from(document.querySelectorAll('main button')).find(node=>node.textContent==='Rerun').click();await changed;return {path:location.pathname,calls};}finally{window.fetch=original;}
 })()`);
 check(rerun.path==='/runs/55555555'&&rerun.calls.length===1,'rerun did not navigate once '+JSON.stringify(rerun));
 await loaded('/runs/77777777','.steps a.row');
 const promotion=await evaluate(`(async()=>{
  const original=window.fetch,calls=[];
  window.fetch=(path,options)=>{if(path==='/mcp'&&JSON.parse(options.body).params.name==='promote')calls.push(JSON.parse(options.body).params);return original(path,options);};
  const changed=new Promise(resolve=>{const observer=new MutationObserver(()=>{if(document.querySelector('#notice').textContent.includes('Request accepted.')){observer.disconnect();resolve();}});observer.observe(document.querySelector('#notice'),{childList:true,subtree:true});});
  try{Array.from(document.querySelectorAll('main button')).find(node=>node.textContent==='Promote').click();await changed;return calls;}finally{window.fetch=original;}
 })()`);
 check(promotion.length===1&&promotion[0].arguments.sha==='1234567890abcdef1234567890abcdef12345678','promotion did not use the tested commit');
 await loaded('/repos','.repos a.row');check((await evaluate(`document.querySelector('.repos').textContent`)).includes('api'),'repo absent');
 await loaded('/issues','.issues a.row');
 await loaded('/status','.server-facts');
 await loaded('/runs/33333333','.steps a.row');
 check((await evaluate(`document.querySelector('main').textContent`)).includes('Release'),'hold action absent');
 await loaded('/runs?view=all','.runs a.row');
 const liveCheck = await evaluate(`(async()=>{
  const original=window.fetch, view=screen, originalRead=view.read;
  let pending=[], outstanding=0, maximum=0, reads=0, ready, changed;
  const waiting=new Promise(resolve=>ready=resolve), refreshed=new Promise(resolve=>changed=resolve);
  view.read=async()=>{reads++;await originalRead();changed();};
  window.fetch=(path,options)=>{
   if(path!=='/api/events/wait')return original(path,options);
   outstanding++;maximum=Math.max(maximum,outstanding);
   return new Promise((resolve,reject)=>{
    const abort=()=>{outstanding--;reject(new DOMException('Aborted','AbortError'));};
    options.signal.addEventListener('abort',abort,{once:true});
    pending.push(()=>{options.signal.removeEventListener('abort',abort);outstanding--;resolve(new Response(JSON.stringify({events:[{id:1}],next_after_id:1}),{headers:{'Content-Type':'application/json'}}));});
    ready();
   });
  };
  try{
   const rows=document.querySelectorAll('.runs a.row');rows[1].focus();
   view.waiting.abort();await waiting;
   pending.shift()();await refreshed;
   const focused=document.activeElement.dataset.key;
   document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'j',bubbles:true}));
   const keyboard=document.activeElement.dataset.key;
   return {maximum,reads,focused,keyboard,cursor:view.cursor};
  }finally{view.controller.abort();window.fetch=original;}
 })()`);
 check(liveCheck.maximum===1&&liveCheck.reads===1&&liveCheck.focused==='22222222222222222222222222222222'&&liveCheck.keyboard==='33333333333333333333333333333333'&&liveCheck.cursor===1,'live refresh or keyboard focus failed '+JSON.stringify(liveCheck));
 await loaded('/runs/33333333','.steps a.row');
 const interaction = await evaluate(`(async()=>{
  const original = window.fetch;
  let calls = [];
  window.fetch = async(path, options) => {
   if (path === "/mcp" && options?.body) {
    const request = JSON.parse(options.body);
    if (request.params.name !== "events_wait") calls.push(request.params);
   }
   return original(path,options);
  };
  let wait;
  const changed = new Promise(resolve=>wait=resolve);
  const observer = new MutationObserver(()=>{if(document.querySelector('#notice').textContent.includes('This run cannot be cancelled.')){observer.disconnect();wait();}});
  observer.observe(document.querySelector('#notice'),{childList:true,subtree:true});
  window.confirm = () => true;
  Array.from(document.querySelectorAll('main button')).find(node=>node.textContent==='Cancel').click();
  await changed;
  const refusal = document.querySelector('#notice').textContent;
  window.fetch = original;
  return {calls,refusal};
 })()`);
 check(interaction.calls.length===1 && interaction.calls[0].name==='run_cancel' && interaction.calls[0].arguments.reason==='web UI','action replayed or arguments changed');
 check(interaction.refusal.includes('Read the current run.')&&interaction.refusal.includes('complete server detail'),'server refusal changed');
 const streamBounds = await evaluate(`(async()=>{
  const original = window.fetch, results = [];
  try {
   for (const bytes of [1048576,1048577]) {
    window.fetch = async()=>new Response('x'.repeat(bytes));
    const regions = {output:h('pre'),status:h('div')};
    await streamLog('/api/runs/12345678',{node_id:'node',container:'main'},{regions,signal:new AbortController().signal});
    results.push({input:bytes,output:new TextEncoder().encode(regions.output.textContent).length,notice:regions.status.textContent});
   }
   return results;
  } finally {window.fetch=original;}
 })()`);
 check(streamBounds.every(item=>item.output===1048576)&&!streamBounds[0].notice&&streamBounds[1].notice,'stream byte boundary failed');
 const logEdges = await evaluate(`(async()=>{
  const regions={output:h('pre'),status:h('div'),controls:h('div')};
  appendLive(regions,'😀'.repeat(262144)+'ab');
  const unicode={bytes:new TextEncoder().encode(regions.output.textContent).length,replacement:regions.output.textContent.includes('�')};
  const original=window.fetch,view={logs:new AbortController()};
  let reads=0,release,ready;
  const done=new Promise(resolve=>ready=resolve);
  const observer=new MutationObserver(()=>{if(regions.output.textContent==='fresh'){observer.disconnect();ready();}});
  observer.observe(regions.output,{childList:true,subtree:true});
  window.fetch=async()=>{
   reads++;
   if(reads===1)return new Promise(resolve=>release=()=>resolve(new Response(JSON.stringify({content:'first',meta:{follow:false}}))));
   return new Response(JSON.stringify({content:'fresh',containers:[{node_id:'failed',container:'init-artifact-oberth'},{node_id:'failed',container:'main'}],meta:{follow:false}}));
  };
  try{
   const pending=loadLog(view,'/api/runs/12345678',{step:'build'},regions,false);
   view.logDirty=true;release();await pending;await done;
   const copied={output:h('pre'),status:h('div'),controls:h('div')};
   let copyReads=0;
   const copyPages=[{content:'earlier',meta:{follow:true}},{content:'earlier',meta:{copying:true,follow:false}},{content:'copied',meta:{copying:false,follow:false}}];
   window.fetch=async(input,init)=>String(input.url||input).includes('/api/runs/12345678/logs?')?new Response(JSON.stringify(copyPages[copyReads++])):original(input,init);
   await loadLog({logs:new AbortController()},'/api/runs/12345678',{step:'build'},copied,false);
   return {unicode,reads,content:regions.output.textContent,source:regions.status.textContent,copyReads,copyContent:copied.output.textContent};
  }finally{view.logs.abort();window.fetch=original;}
 })()`);
 check(logEdges.unicode.bytes<=1048576&&!logEdges.unicode.replacement&&logEdges.reads===2&&logEdges.content==='fresh'&&logEdges.source.includes('Container: init-artifact-oberth')&&logEdges.source.includes('Container: main')&&logEdges.copyReads===3&&logEdges.copyContent==='copied','live log edge check failed '+JSON.stringify(logEdges));
 
 await evaluate(`localStorage.setItem('oberth.token','invalid')`);
 await loaded('/runs','#signin:not([hidden])');
 const auth = await evaluate(`({reason:document.querySelector('#notice').textContent,password:document.querySelector('#signin input').type,hidden:document.querySelector('main').hidden})`);
 check(auth.reason.includes('Caller credentials are invalid.')&&auth.reason.includes('Reconnect with a current bearer')&&auth.hidden&&auth.password==='password','401 form or refusal lost '+JSON.stringify(auth));
 const errors=events.filter(event=>event.method==='Runtime.exceptionThrown');
 check(!errors.length,'script exceptions '+JSON.stringify(errors));
 const origins=events.filter(event=>event.method==='Network.requestWillBeSent').map(event=>event.params.request.url).filter(url=>!url.startsWith(origin+'/')&&!url.startsWith('data:'));
 check(!origins.length,'external page request');
 await writeFile(`${shots}/browser-checks.json`,JSON.stringify({results,scriptErrors:errors.length,externalRequests:origins,interaction,streamBounds,auth,liveCheck,logEdges,intermediate,rerun,promotion,formats},null,2));
 return {results,formats};

}
