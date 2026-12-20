import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {waitForWebPage} from './web-protection-fixture.mjs';

export async function holdStats(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const statsFetch=fetch;
  window.fetch=(path,options)=>{
   if(new URL(path,location.href).pathname!=='/mcp'||JSON.parse(options.body).params?.name!=='run_hold_stats')return statsFetch(path,options);
   window.uiStatsArgs=JSON.parse(options.body).params.arguments;
   window.uiStatsReads=(window.uiStatsReads||0)+1;
   const counts={holds_with_exec_patch_or_resume:3,holds_resumed:4,holds_passed:3,holds_failed:1,minutes_not_repeated:32.5,minutes_not_repeated_samples:2,minutes_not_repeated_unknown:1,superseded_while_held:1,holds_opened:6,holds_not_opened:4,holds_not_opened_told:3,holds_not_opened_untold:1,expired_holds:3,cancelled_while_held:2,not_opened_reasons:[{reason:'expired',count:2},{reason:'cancelled',count:2}],window_run_count:10,run_count:4,exec_sessions:12,holds_offered:10,resumes:4,median_exec_sessions_per_run:1,median_holds_offered_per_run:.5,median_resumes_per_run:.5,
    skew_note:'one run exceeds 25% of activity',failed_steps:8,assisted_failed_runs:3,holds_not_offered:2,not_offered_reasons:[{reason:'not armed: reads a secret',count:2}],failed_steps_without_recorded_hold:2,unrecorded_hold_reasons:[{reason:'before hold: failed before starting',count:1},{reason:'before hold: Pod refused by the cluster',count:1}],resumed_passed_runs:2,resumed_failed_runs:1,resumed_unknown_runs:1,steps_continued:4,successful_continuations:3,median_run_minutes:2.1386021323833333,refusal_count:3,refusals:[{reason:'hold changed',count:3}],released_holds:1,release_reasons:[{reason:'other: source change',count:1}],patches_captured:2,
    hold_to_resume_seconds:7.1622517844999996,hold_to_resume_samples:2,hold_to_resume_unknown:1,
    top_exec_runs:[{id:'0123456789abcdef0123456789abcdef',repo:window.uiStatsRepo||'github/oberthci/oberth-ui-repository',count:10,share_percent:83.333},{id:'11111111111111111111111111111111',repo:'github/oberthci/oberth-ui-repository',count:2,share_percent:16.667}],
    top_hold_runs:[{id:'abcdef0123456789abcdef0123456789',repo:'github/oberthci/oberth-ui-repository',count:9,share_percent:90},{id:'22222222222222222222222222222222',repo:'github/oberthci/'+ 'a'.repeat(100),count:1,share_percent:10}]};
   const history={all:{median_minutes:169,episodes:21},with_passing_resume:{median_minutes:201,episodes:12},without_passing_resume:{median_minutes:120,episodes:9},open_episodes:7};
   const repaired=[{run_id:'33333333333333333333333333333333',next_clean_run_passed:false},{run_id:'44444444444444444444444444444444'}];
   if(window.uiStatsUnknown)history.without_passing_resume={episodes:0};
   if(window.uiStatsUnknown)for(const key of ['median_run_minutes','hold_to_resume_seconds'])counts[key]=null;
   return Promise.resolve(new Response(JSON.stringify({jsonrpc:'2.0',id:JSON.parse(options.body).id,result:{structuredContent:{red_to_green:history,repaired_runs:repaired,claims:{live_by_source:{push:0,run:2,explicit:3},ended_unrenewed_24h:4},totals:counts,repositories:[{...counts,repo:'github/oberthci/oberth-ui-repository',exec_sessions:9,holds_offered:8,resumes:3,median_exec_sessions_per_run:2,median_holds_offered_per_run:1.5,median_resumes_per_run:1},{...counts,repo:'github/oberthci/'+ 'a'.repeat(100),window_run_count:2,run_count:1,exec_sessions:1,holds_offered:0,resumes:0,median_exec_sessions_per_run:1,median_holds_offered_per_run:0,median_resumes_per_run:0}],
    participants_since:'2026-11-16T19:22:00Z',participants_partial:true,since:'2026-11-15T20:22:00Z',until:'2026-11-16T20:22:00Z',covered_through:'2026-11-16T20:20:00Z',refusals_since:'2026-11-16T19:22:00Z',covered_sequence:42}}})));
  };`});
 const results=[],started=performance.now();
 try {
  for(const width of [390,1280,1480])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:false});
   await client.loaded('/status?since=24h','.stats-details');
   await client.evaluate(`theme(${JSON.stringify(palette)});screen.reading`);
   const entry=await client.evaluate(`(()=>{
    const panel=document.querySelector('.stats-details'), summary=panel.firstElementChild, bounds=summary.getBoundingClientRect();
    return {open:panel.open,top:bounds.top,bottom:bounds.bottom,header:document.querySelector('.hd').getBoundingClientRect().bottom,
     viewport:innerHeight,reads:window.uiStatsReads,rows:panel.querySelectorAll('.setting-row').length};
   })()`);
   check(entry.open&&entry.top>=Math.max(0,entry.header)&&entry.bottom<=entry.viewport&&entry.reads===1&&entry.rows>0,
    'since address must reveal the statistics after one read '+JSON.stringify({width,palette,entry}));
  }
  const since='2026-11-15T20:22:00+01:00/2026-11-16T20:22:00+02:00';
  for(const width of [320,1440])for(const palette of ['dark','light'])for(const address of [since,encodeURIComponent(since)]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:950,deviceScaleFactor:1,mobile:false});
   await client.loaded('/status?since='+address,'.stats-details');
   await waitForWebPage(client,'statistics were read','!!window.uiStatsArgs');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const args=await client.evaluate('window.uiStatsArgs');
   check(args?.since===since&&args?.view==='full','stats address must keep its RFC3339 offset and request full rows '+JSON.stringify({width,palette,args}));
  }
  await client.loaded('/status?since=unreadable&run=invented-run','.stats-details');
  await waitForWebPage(client,'statistics were read','!!window.uiStatsArgs');
  const args=await client.evaluate('window.uiStatsArgs');
  check(args?.run==='invented-run'&&args?.view==='full'&&!('since' in args),'stats address did not select only the run '+JSON.stringify(args));
  await client.loaded('/status?run=invented-run','.stats-details');
  await client.evaluate('screen.reading');
  check(await client.evaluate('!document.querySelector(".stats-details").open && window.uiStatsReads === 1'),
   'run-only stats address must retain its closed disclosure and read the selected run');
  for(const gutter of [15,17]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:950,deviceScaleFactor:1,mobile:false});
   await client.loaded('/status?since=24h','.setting-row');
   await classicScrollbar(client,gutter);
   for(const unknown of [false,true]) {
   // Live refreshes reuse the statistics read when the screen opened; opening the disclosure reads them again.
   const reads=await client.evaluate(`(async()=>{
    window.uiStatsUnknown=${unknown};await screen.reading;
    const panel=main.querySelector('.stats-details');
    if(panel.open){const closed=new Promise(resolve=>panel.addEventListener('toggle',resolve,{once:true}));panel.open=false;await closed;}
    const opened=window.uiStatsReads;
    await refresh(screen);await refresh(screen);const live=window.uiStatsReads;
    const toggled=new Promise(resolve=>panel.addEventListener('toggle',resolve,{once:true}));panel.open=true;await toggled;await screen.reading;
    return {opened,live,disclosure:window.uiStatsReads};
   })()`);
   check((unknown||reads.opened===1)&&reads.live===reads.opened&&reads.disclosure===reads.opened+1,'fix-resume statistics read on a live refresh or not on disclosure '+JSON.stringify(reads));
   // Geometry shares the mounted disclosure across themes and widths; the two data variants each exercise its read lifecycle.
   for(const width of [320,375,700,1000,1100,1440,1920])for(const palette of ([1100,1920].includes(width)?['dark','light']:['dark','light'])) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:950,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   await client.evaluate('document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))');
   const metrics=await client.evaluate(`(()=>{
    const region=document.querySelector('[aria-label="Fix-resume statistics"]');
    const stamps=[...region.closest('details').querySelectorAll('time')],reads=uiStatsReads,before=Date.now;
    try {Date.now=()=>before()+60000;refreshTimes();} finally {Date.now=before;}
    const times=stamps.map(node=>({at:node.dateTime,text:node.textContent,title:node.title}));
    const extraReads=uiStatsReads-reads;
    const rows=[...region.querySelectorAll('.setting-row')].map(row=>{
     const style=getComputedStyle(row),link=row.querySelector('a'),cells=[...row.children].map(cell=>{
      const box=cell.getBoundingClientRect(),cellStyle=getComputedStyle(cell),walker=document.createTreeWalker(cell,NodeFilter.SHOW_TEXT),rects=[];
      let text;while((text=walker.nextNode())){const range=document.createRange();range.selectNodeContents(text);rects.push(...[...range.getClientRects()].filter(rect=>rect.width));}
      return {start:rects[0]?.left,end:rects.at(-1)?.right,padding:parseFloat(cellStyle.paddingLeft),visible:cell.checkVisibility(),width:box.width,text:cell.textContent,title:cell.title,identifier:cell.classList.contains('stats-repo'),whole:rects.every(rect=>rect.left>=box.left-.5&&rect.right<=box.right+.5),
       oneLine:rects.every(rect=>Math.abs(rect.top-rects[0].top)<1),ellipsis:cellStyle.textOverflow==='ellipsis'};
     });
     return {run:link?new URL(link.href).pathname:null,sub:row.classList.contains('stats-sub'),cells,nowrap:style.whiteSpace==='nowrap',height:row.getBoundingClientRect().height,scroll:row.scrollWidth,client:row.clientWidth};
    });
    const links=[...region.querySelectorAll('a')].map(link=>({text:link.textContent,title:link.title,path:new URL(link.href).pathname}));
    region.querySelector('a').closest('.setting-row').scrollIntoView({block:'center'});
    const headings=['Top exec runs (up to 5)','Top hold runs (up to 5)'].map(label=>rows.filter(row=>row.cells[0].text===label).length);
    return {times,extraReads,rows,links,headings,text:region.closest('details').textContent,pageWidth:document.documentElement.scrollWidth,pageClient:document.documentElement.clientWidth,regionWidth:region.clientWidth,
     regionScroll:region.scrollWidth,regionOverflow:getComputedStyle(region).overflowX,settingsColumns:getComputedStyle(document.querySelector('.cfg-table .thead')).gridTemplateColumns.split(' ').length};
   })()`);
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(client.artifacts+'/hold-stats-'+width+'-'+palette+'-'+gutter+'-'+(unknown?'unknown':'known')+'.png',Buffer.from(shot.data,'base64'));
   const result={width,palette,gutter,unknown,reads,...metrics};results.push(result);
   const context=JSON.stringify(result);
   const repoIndex=result.rows.findIndex(row=>row.cells[0].text==='github/oberthci/oberth-ui-repository');
   check(JSON.stringify(result.rows.slice(repoIndex+2,repoIndex+8).map(row=>row.cells.map(cell=>cell.text)))===JSON.stringify([['Exec sessions','9'],['Median execs/run','2'],['Holds offered','8'],['Median holds/run','1.5'],['Resumes','3'],['Median resumes/run','1']]),'stats repository values missing from visible rows '+context);
   for(const [label,value] of [['Steps continued','4'],['Successful continuations','3']]) {
    const rows=result.rows.filter(row=>row.cells[0].text===label);
    check(rows.length===3&&rows.every(row=>row.cells[1].text===value),'stats continuation counters missing from totals or repositories '+context);
   }
   const longRepoIndex=result.rows.findIndex(row=>row.cells[0].text==='github/oberthci/'+ 'a'.repeat(100));
   check(JSON.stringify(result.rows.slice(longRepoIndex+2,longRepoIndex+8).map(row=>row.cells.map(cell=>cell.text)))===JSON.stringify([['Exec sessions','1'],['Median execs/run','1'],['Holds offered','0'],['Median holds/run','0'],['Resumes','0'],['Median resumes/run','0']]),'stats long repository values missing from visible rows '+context);
   check([repoIndex,longRepoIndex].every(index=>result.rows.slice(index+2,index+8).every(row=>row.sub&&row.cells[0].padding>result.rows[2].cells[0].padding)),'repository statistics must be visibly scoped '+context);
   const repos=['github/oberthci/oberth-ui-repository','github/oberthci/oberth-ui-repository','github/oberthci/oberth-ui-repository','github/oberthci/'+ 'a'.repeat(100)];
   const runRows=result.rows.flatMap((row,index)=>row.run?[{run:row,repo:result.rows[index+1]}]:[]);
   check(runRows.length===4&&runRows.every(({run,repo},index)=>run.run===result.links[index].path&&repo?.sub&&repo.cells[0].identifier&&repo.cells[0].visible&&repo.cells[0].text===repos[index]&&repo.cells[1].text===''&&repo.cells[0].padding>run.cells[0].padding&&repo.cells.every(cell=>cell.oneLine)),'top run repositories must be indented one-line rows '+context);
   check(result.rows.every(row=>!row.cells[1].title),'stats values must not repeat visible facts in hover titles '+context);
   check(result.rows.some(row=>row.cells[0].text==='Of cancelled: superseded'&&row.cells[0].visible&&row.cells[0].whole),'of cancelled qualifier must be visible '+context);
   check(result.times.length===5&&result.times.every(time=>/ago$/.test(time.text)&&/GMT\+0100/.test(time.title))&&result.times[1].text==='1m ago'&&result.extraReads===0,'stats timestamps missed shared local refresh '+context);
   check(result.headings.every(count=>count===1),'stats heading repeated on contribution rows '+context);
   check(result.pageClient===result.width-result.gutter&&result.pageWidth<=result.pageClient&&result.regionWidth<=result.pageClient&&result.regionScroll<=result.regionWidth&&!['auto','scroll'].includes(result.regionOverflow),'stats region must fit without sideways scrolling '+context);
   const edges=result.rows.map(row=>row.cells[1]).filter(cell=>cell.text.trim()).map(cell=>cell.end);
   check(edges.every(edge=>Math.abs(edge-edges[0])<.75),'stats values must share one value column '+context);
   check(result.rows.filter(row=>row.cells[0].identifier).every(row=>row.cells[0].width===result.rows[0].cells[0].width&&(width<700||row.cells[0].text!=='github/oberthci/oberth-ui-repository'||row.cells[0].whole)),'stats repository identifiers or row borders clipped '+context);
   check(result.rows.every(row=>row.nowrap&&row.height<36&&row.scroll<=row.client&&row.cells.every(cell=>cell.oneLine&&(cell.identifier?cell.title===cell.text:cell.whole&&!cell.ellipsis))),'stats rows overlap, wrap or clip '+context);
   check(result.rows.every(row=>row.cells.length===2)&&result.settingsColumns===3,'stats columns changed effective settings '+context);
   check(['one run exceeds 25% of activity','Totals10 runs','Assisted runs4','Next clean run','33333333333333333333333333333333no pass','44444444444444444444444444444444unknown','Episodes closed21','With a passing resume3h 21m','Without a passing resume'+(result.unknown?'unknown':'2h 0m'),'Of cancelled: superseded1','With exec, patch or resume3','Notice returned to an agent3','Notice returned to nobody1','Minutes not repeated (max)32.5','upper bound; each resumed run still needs a clean run','Opened (claim/look/exec/resume)6','Holds not opened4','Resumed, passed / failed3 / 1','Expired holds3','Cancelled while held2','expired2','cancelled2','Exec sessions12','Median execs/run1','Holds offered10','Median holds/run0.5','Resumes4','Median resumes/run0.5','github/oberthci/oberth-ui-repository10 runs','83.3%','90.0%','Median hold to resume'+(result.unknown?'unknown':'7s'),'Hold to resume samples2','Hold to resume unknown1','Failed steps8','Runs passed after resume2','Steps continued4','Successful continuations3','not armed: reads a secret2','hold changed3','before hold: failed before starting1','before hold: Pod refused by the cluster1','other: source change1','Live push claims0','Live run claims2','Live explicit claims3','Unrenewed claims (24h)4','Median unassisted run'+(result.unknown?'unknown':'2m 8s')].every(text=>result.text.includes(text)),'stats values missing '+context);
   check(result.links.length===4&&result.links.every(link=>link.title.length===32&&link.path==='/runs/'+link.title&&link.text===link.title.slice(0,12)),'short stats IDs lack full hover or link targets '+context);
   }
   }
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:950,deviceScaleFactor:1,mobile:false});
  for(const repository of ['github/oberthci/oberth-colors','github/oberthci/oberth-release']) {
  const canonical=await client.evaluate(`(async()=>{
   theme('dark');window.uiStatsRepo=${JSON.stringify(repository)};window.uiStatsUnknown=false;screen.stats=null;await refresh(screen);await screen.reading;
   const node=[...document.querySelectorAll('.stats-sub .stats-repo')].find(n=>n.title===uiStatsRepo),box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);
   return {text:node.textContent,title:node.title,client:node.clientWidth,scroll:node.scrollWidth,padding:getComputedStyle(node).paddingLeft,ink:range.getBoundingClientRect().right,right:box.right};
  })()`);
  check(canonical.text===canonical.title&&canonical.scroll<=canonical.client&&canonical.ink<=canonical.right+.5,'canonical stats repository must stay whole at 320px '+JSON.stringify(canonical));
  results.push({width:320,kind:'canonical-repository',canonical});
  }
  await writeFile(client.artifacts+'/hold-stats-metrics.json',JSON.stringify(results,null,2)+'\n');
  step('UI hold-stats: '+((performance.now()-started)/1000).toFixed(2)+'s ('+results.length+' cases)');
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate('theme("dark")');
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
}
