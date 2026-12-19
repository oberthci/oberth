import {milestoneToolbar} from './milestone-toolbar.mjs';
import {ownerPolish} from './owner-polish.mjs';
import {clearMilestones} from './milestone-focus.mjs';
import {themeContrast} from './theme-browser.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {repoFilters} from './shared-tabs.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function polish(client,{baseline=process.argv.includes('--baseline')}={}) {
 if(!baseline){await milestoneToolbar(client);await ownerPolish(client);}
 const fixture=workspaceFixture();
 const base=fixture.issues[0];
 fixture.issues=[
  {...base,id:301,milestone:102,title:'Check the new release',work_status:''},
  {...base,id:302,milestone:103,title:'Review the release notes',lock:null,work_status:'review'},
  {...base,id:303,milestone:104,title:'Wait for credentials',lock:null,work_status:'waiting',waiting_reason:'needs repository credentials'},
  {...base,id:304,milestone:105,title:'Resume the documentation',lock:null,last_worker:{owner:'writer',ended_at:'2026-11-14T18:22:00Z'},updated_at:'2026-11-15T18:22:00Z'},
  {...base,id:305,milestone:102,title:'Publish the CLI',lock:null,delivery:'merged'},
  {...base,id:306,milestone:103,title:'Completed milestone work',state:'closed',lock:null},
 ];
 fixture.issues.push(...[[301,401,105],[303,403,105],[304,404,104]].map(([from,id,milestone])=>({...fixture.issues.find(i=>i.id===from),id,milestone})));
 fixture.milestones.find(m=>m.id===105).title='A very long milestone title that must give the progress columns their fixed space';
 fixture.milestones=fixture.milestones.filter(m=>m.state==='open');
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
  // Vary the view totals so short and long fractions must align their bars.
  const wideFetch=fetch;window.fetch=async(path,options)=>{
   const response=await wideFetch(path,options);if(new URL(path,location.href).pathname!=='/api/issues')return response;
   const page=await response.json();
   page.workspace.milestones.forEach(({counts},i)=>{
    const open=[27,5,4,29,29][i];
    counts.backlog+=open-counts.open;
    counts.views.backlog=counts.backlog;
    counts.open=open;
    if(i===4)counts.closed=counts.views.closed=2017;
   });
   return new Response(JSON.stringify(page));
  };`}),results=[];
 try {
  for(const view of ['working','idle','blocked','all','review','merged','closed','runs']) {
   await client.loaded(view==='runs'?'/runs?view=all':'/issues?view='+view,view==='runs'?'.runs a.row':'.issues a.row');await client.evaluate('screen.reading');
   for(const width of [320,400,768,1100,1440])for(const palette of ['dark','light']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const contrast=await themeContrast(client);
    const geometry=await client.evaluate(`(()=>{
     const rows=[...document.querySelectorAll('.issues a.row,.milestones .row,.runs a.row')].filter(n=>n.checkVisibility());
     const bars=selector=>[...document.querySelectorAll(selector)].filter(n=>n.checkVisibility()).map(n=>{const r=n.getBoundingClientRect();return {left:r.left,width:r.width};});
     const parts=selector=>[...document.querySelectorAll(selector)].filter(n=>n.checkVisibility()).map(n=>({right:n.getBoundingClientRect().right,align:getComputedStyle(n).textAlign,whole:n.scrollWidth<=n.clientWidth}));
     const fractions=parts('.ms-fraction'),counts=parts('.ms-row .ms-count'),progress=[...document.querySelectorAll('.milestones:not(.run-side):not(.page-side) .ms-row')].map(row=>({columns:row.children.length,pieces:row.querySelector('.ms-done').children.length}));
     return {overflow:document.documentElement.scrollWidth>innerWidth,rows:rows.map(n=>({text:n.textContent.slice(0,100),height:n.getBoundingClientRect().height,scroll:n.scrollWidth>n.clientWidth,wrap:getComputedStyle(n).whiteSpace})),side:bars('.ms-row .done-bar'),fractions,counts,progress,headings:document.querySelectorAll('.issue-group').length,activity:[...document.querySelectorAll('.issues .touched')].map(n=>n.checkVisibility()),info:document.querySelectorAll('.row .state .status-info').length,header:document.querySelector('.milestones .head')?.textContent};
    })()`);
    if(!baseline){
     check(geometry.side.every(b=>Math.abs(b.left-geometry.side[0].left)<=1&&Math.abs(b.width-geometry.side[0].width)<=1),'milestone bars do not align '+JSON.stringify({view,width,palette,geometry}));
     for(const parts of [geometry.fractions,geometry.counts])check(parts.every(f=>f.whole&&f.align==='right'&&Math.abs(f.right-parts[0].right)<=1),'fractions or counts do not align');
     check(geometry.progress.every(row=>row.columns===2&&row.pieces===2),'milestones need one name and one bar/fraction progress column');
     check(!geometry.overflow&&geometry.rows.every(r=>!r.scroll&&r.wrap==='nowrap'&&[37,38,44].includes(r.height)),'polish row overflow '+JSON.stringify({view,width,palette,geometry}));
     check(geometry.headings===0,'issues must be one plain list');
     if(view!=='blocked'&&view!=='runs')check(geometry.activity.length>1&&geometry.activity.every(visible=>visible===geometry.activity[0])&&(width>=1100||!geometry.activity[0]),'Last activity header and cells yield together when titles need room '+JSON.stringify({view,width,palette,activity:geometry.activity}));
     check(geometry.info===0,'row info icons remain');
    }
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/${view}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
    if(view==='all') {
     const clip=await client.evaluate(`(()=>{const n=document.querySelector(innerWidth>=1100?'.milestones':'.milestone-picker'),r=n.getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height,scale:1};})()`);
     const side=await client.cdp('Page.captureScreenshot',{format:'png',clip});await writeFile(`${client.artifacts}/milestones-${width}-${palette}.png`,Buffer.from(side.data,'base64'));
    }
    results.push({view,width,palette,contrast,...geometry});
   }
   if(!baseline) {
    // Resize within each media-query interval, with the viewport set to that interval.
    const edges=[320,340,360,384,411,430,480,500,520,600,620,640,680,740,760,761,800,820,840,850,900,920,1000,1024,1100,1200,1280,1340,1400,1441];
    for(let i=0;i<edges.length-1;i++) {
     await client.cdp('Emulation.setDeviceMetricsOverride',{width:edges[i],height:1000,deviceScaleFactor:1,mobile:false});
     const bad=await client.evaluate(`(()=>{
      let bad=null;for(let width=${edges[i]};width<${edges[i+1]};width++) {
       document.documentElement.style.width=width+'px';
       const rows=[...document.querySelectorAll('.issues a.row,.milestones .row,.runs a.row')].filter(n=>n.checkVisibility());
       if(rows.some(n=>n.scrollWidth>n.clientWidth||![37,38,44].includes(n.getBoundingClientRect().height))){bad={width,rows:rows.filter(n=>n.scrollWidth>n.clientWidth).map(n=>n.className)};break;}
      }document.documentElement.style.width='';return bad;
     })()`);
     check(!bad,'one-line width sweep '+JSON.stringify({view,bad}));
    }
   }
  }
  if(!baseline)await selectionControls(client);
  results.push({repoFilters:await repoFilters(client,{baseline})});
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

async function selectionControls(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
 await client.loaded('/issues?view=all&milestone=102','.issues a.row');
 await client.evaluate(`document.querySelector('.ms-row[data-key="103"]').click();void 0`);await client.evaluate('screen.reading');
 check(await client.evaluate(`new URLSearchParams(location.search).get('milestones')==='102,103'&&document.querySelectorAll('.ms-row[aria-current=true]').length===2&&document.querySelectorAll('.repo-dimmed').length>0&&document.querySelectorAll('.issues a.row').length===3`),'milestone multi-select did not combine scopes');
 for(const palette of ['dark','light']) {
  await client.evaluate(`theme(${JSON.stringify(palette)})`);
  await themeContrast(client);
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/selected-milestones-1440-${palette}.png`,Buffer.from(shot.data,'base64'));
 }
 await clearMilestones(client);
 check(await client.evaluate(`!new URLSearchParams(location.search).has('milestones')&&document.querySelectorAll('.issues a.row').length===8&&!document.querySelector('.milestones .repo-reset')`),'milestone Reset did not clear selection');
 await client.loaded('/issues?view=all&milestone=101','.issues a.row');
 await client.evaluate(`document.querySelector('.ms-row[data-key="102"]').click();void 0`);await client.evaluate('screen.reading');
 check(await client.evaluate(`new URLSearchParams(location.search).get('milestone')==='102'&&document.querySelectorAll('.ms-row[aria-current=true]').length===1`),'clicking child must replace selected parent');
 // All descriptions must fit two lines even at the smallest supported width.
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:1000,deviceScaleFactor:1,mobile:false});
 const long=await client.evaluate(`(()=>{const failures=[];for(const word of Object.keys(statusGlossary)){const button=statusInfo(word);main.append(button);button.focus();const tip=document.getElementById(button.getAttribute('aria-describedby'));if(tip.getBoundingClientRect().height>2*18+18)failures.push({word,height:tip.getBoundingClientRect().height});button.blur();button.remove();}return failures;})()`);
 check(!long.length,'glossary exceeds two lines '+JSON.stringify(long));
}
