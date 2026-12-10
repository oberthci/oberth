import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

export async function holdStats(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const statsFetch=fetch;
  window.fetch=(path,options)=>{
   if(new URL(path,location.href).pathname!=='/mcp'||JSON.parse(options.body).params?.name!=='run_hold_stats')return statsFetch(path,options);
   window.uiStatsReads=(window.uiStatsReads||0)+1;
   const counts={superseded_while_held:1,holds_picked_up:6,holds_not_picked_up:4,expired_holds:3,cancelled_while_held:2,not_picked_up_reasons:[{reason:'expired',count:2},{reason:'run cancelled',count:2}],run_count:4,exec_sessions:12,holds_offered:10,resumes:4,median_exec_sessions_per_run:1,median_holds_offered_per_run:.5,median_resumes_per_run:.5,
    skew_note:'one run exceeds 25% of activity',time_saved_seconds:7200,median_time_saved_seconds:3600,time_saved_resumes:2,time_saved_unknown:1,
    hold_to_resume_seconds:60,hold_to_resume_samples:2,hold_to_resume_unknown:1,
    top_exec_runs:[{id:'0123456789abcdef0123456789abcdef',repo:'origin/team/widget',count:10,share_percent:83.333},{id:'11111111111111111111111111111111',repo:'origin/team/widget',count:2,share_percent:16.667}],
    top_hold_runs:[{id:'abcdef0123456789abcdef0123456789',repo:'origin/team/widget',count:9,share_percent:90},{id:'22222222222222222222222222222222',repo:'origin/team/widget',count:1,share_percent:10}]};
   if(window.uiStatsUnknown)for(const key of ['time_saved_seconds','median_time_saved_seconds','hold_to_resume_seconds'])counts[key]=null;
   return Promise.resolve(new Response(JSON.stringify({jsonrpc:'2.0',id:JSON.parse(options.body).id,result:{structuredContent:{totals:counts,repositories:[{...counts,repo:'origin/team/widget'}],
    since:'2026-11-15T20:22:00Z',until:'2026-11-16T20:22:00Z',covered_through:'2026-11-16T20:20:00Z',refusals_since:'2026-11-16T19:22:00Z',covered_sequence:42}}})));
  };`});
 const results=[];
 try {
  for(const width of [1280,360])for(const unknown of [false,true]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:950,deviceScaleFactor:1,mobile:false});
   await client.loaded('/status','.setting-row');
   // Live refreshes reuse the statistics read when the screen opened; opening the disclosure reads them again.
   const reads=await client.evaluate(`(async()=>{
    window.uiStatsUnknown=${unknown};await screen.reading;const opened=window.uiStatsReads;
    await refresh(screen);await refresh(screen);const live=window.uiStatsReads;
    const panel=[...main.querySelectorAll('details')].find(panel=>panel.querySelector('summary')?.textContent==='Fix-resume details · last 24h');
    const toggled=new Promise(resolve=>panel.addEventListener('toggle',resolve,{once:true}));panel.open=true;await toggled;await screen.reading;
    return {opened,live,disclosure:window.uiStatsReads};
   })()`);
   check(reads.opened===1&&reads.live===1&&reads.disclosure===2,'fix-resume statistics read on a live refresh or not on disclosure '+JSON.stringify(reads));
   const metrics=await client.evaluate(`(()=>{
    const region=document.querySelector('[aria-label="Fix-resume statistics"]');
    const stamps=[...region.closest('details').querySelectorAll('time')],reads=uiStatsReads,before=Date.now;
    try {Date.now=()=>before()+60000;refreshTimes();} finally {Date.now=before;}
    const times=stamps.map(node=>({at:node.dateTime,text:node.textContent,title:node.title}));
    const extraReads=uiStatsReads-reads;
    const rows=[...region.querySelectorAll('.setting-row')].map(row=>{
     const style=getComputedStyle(row),cells=[...row.children].map(cell=>{
      const box=cell.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(cell);
      const rects=[...range.getClientRects()].filter(rect=>rect.width);
      return {text:cell.textContent,whole:rects.every(rect=>rect.left>=box.left-.5&&rect.right<=box.right+.5),
       oneLine:rects.every(rect=>Math.abs(rect.top-rects[0].top)<1),ellipsis:getComputedStyle(cell).textOverflow==='ellipsis'};
     });
     return {cells,nowrap:style.whiteSpace==='nowrap',height:row.getBoundingClientRect().height};
    });
    const links=[...region.querySelectorAll('a')].map(link=>({text:link.textContent,title:link.title,path:new URL(link.href).pathname}));
    region.scrollLeft=region.scrollWidth;
    const edge=region.getBoundingClientRect(),last=region.querySelector('.setting-row:last-child > span:last-child').getBoundingClientRect();
    const scrollReachable=last.right<=edge.right+1;
    region.scrollLeft=0;region.scrollIntoView({block:'center'});
    const headings=['Top exec runs (up to 5)','Top hold runs (up to 5)'].map(label=>rows.filter(row=>row.cells[0].text===label).length);
    return {times,extraReads,rows,links,headings,text:region.textContent,pageWidth:document.documentElement.scrollWidth,regionWidth:region.clientWidth,
     scrollReachable,settingsColumns:getComputedStyle(document.querySelector('.effective-settings .settings-table')).gridTemplateColumns.split(' ').length};
   })()`);
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(client.artifacts+'/hold-stats-'+width+'-'+(unknown?'unknown':'known')+'.png',Buffer.from(shot.data,'base64'));
   results.push({width,unknown,reads,...metrics});
  }
  await writeFile(client.artifacts+'/hold-stats-metrics.json',JSON.stringify(results,null,2)+'\n');
  for(const result of results) {
   const context=JSON.stringify(result);
   check(result.times.length===4&&result.times.every(time=>/ago$/.test(time.text)&&/GMT\+0100/.test(time.title))&&result.times[1].text==='1m ago'&&result.extraReads===0,'stats timestamps missed shared local refresh '+context);
   check(result.headings.every(count=>count===1),'stats heading repeated on contribution rows '+context);
   check(result.rows.length===20&&result.rows.every(row=>row.nowrap&&row.height<36&&row.cells.every(cell=>cell.whole&&cell.oneLine&&!cell.ellipsis)),'stats rows overlap, wrap or clip '+context);
   check(result.pageWidth<=result.width&&result.regionWidth<=result.width&&result.scrollReachable,'stats overflow outside their scroll region '+context);
   check(result.rows.every(row=>row.cells.length===2)&&result.settingsColumns===3,'stats columns changed effective settings '+context);
   check(['Superseded while held1','Holds picked up6','Holds not picked up4','Expired holds3','Cancelled while held2','Not picked up: expired2','Not picked up: run cancelled2','one run exceeds 25% of activity','12 total; 1 median/run','origin/team/widget','83.3%','90.0%',result.unknown?'unknown total; unknown median':'7200s total; 3600s median'].every(text=>result.text.includes(text)),'stats values missing '+context);
   check(result.links.length===4&&result.links.every(link=>link.title.length===32&&link.path==='/runs/'+link.title&&link.text===link.title.slice(0,12)),'short stats IDs lack full hover or link targets '+context);
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
}
