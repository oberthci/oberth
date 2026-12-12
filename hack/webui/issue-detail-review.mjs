import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
const waitingReason='Waiting for the review owner to respond!';

export async function issueDetailReview(client,only) {
 const results=[],cases=['agent','placement','window','reasons'];
 check(!only||cases.includes(only),'unknown detail review case '+only);
 for(const name of cases) {
  if(only&&only!==name)continue;
  const fixture=workspaceFixture(),issue=fixture.issues[0];
  if(name==='agent')Object.assign(issue.lock,{agent:'lane-1',host:'builder',run_id:'22222222abcdef',run_state:'held',run_live:true});
  if(name==='window')issue.activity=Array.from({length:60},(_,i)=>({time:issue.updated_at,kind:'run',summary:'Branch run '+i,status:'passed',run_id:'run-'+i}));
  if(name==='reasons')Object.assign(issue,{work_status:'waiting',lock:null,waiting_reason:waitingReason,waiting_detail:'The full waiting detail stays with the body.',milestone_summary:null,milestone_summary_reason:'Milestone progress unavailable'});
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+(name==='agent'?`const agentMode=new URLSearchParams(location.search).get('agent_state');Object.assign(workspaceData.issues[0].lock,{run_state:agentMode==='lease'?'':agentMode,run_live:agentMode==='held'||agentMode==='running',run_id:agentMode==='lease'?null:'22222222abcdef'});`:'')});
  try {
   const widths=name==='agent'?[320,359,375,700,760,761,1000,1339,1340,1440]:name==='placement'?[375,760,1000,1100,1339,1340,1440]:[320,1000,1440];
   for(const agentMode of name==='agent'?['lease','held','running','cancelled']:['default'])for(const width of widths)for(const tab of name==='window'?['activity']:['description','activity'])for(const gutter of width===320&&['agent','reasons'].includes(name)?[0,15,17]:[0]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    const path='/issues/12154?tab='+tab+(name==='window'?'&activity_page=3':'')+(name==='agent'?'&agent_state='+agentMode:'');
    await client.loaded(path,'.issue h1');await client.evaluate('screen.reading');if(gutter)await classicScrollbar(client,gutter);
    for(const palette of ['auto','light','dark','mono','color']) {
     await client.evaluate(`theme(${JSON.stringify(palette)})`);
     const state=await client.evaluate(`(()=>{
      const side=document.querySelector('[aria-label="This issue"]'),panel=document.querySelector('.issue-list'),rows=[...side.querySelectorAll('.page-fact')],fact=key=>rows.find(n=>n.firstChild.textContent===key),value=fact('Agent').lastChild,holder=value.querySelector('.holder'),suffix=holder?.querySelector('.holder-age'),glyph=holder?.querySelector('svg'),name=holder?.querySelector('.holder-name');
      const whole=n=>{if(!n?.checkVisibility())return false;const range=document.createRange();range.selectNodeContents(n);const box=value.getBoundingClientRect();return [...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5)&&n.scrollWidth<=n.clientWidth+.5;};
      return {above:side.getBoundingClientRect().bottom<=panel.getBoundingClientRect().top,beside:side.getBoundingClientRect().left>=panel.getBoundingClientRect().right-1,keys:rows.every(r=>r.firstChild.checkVisibility()),suffix:suffix?.textContent,suffixWhole:whole(suffix),glyph:!!glyph&&glyph.checkVisibility(),nameWhole:whole(name),nameRoom:!!suffix&&value.clientWidth>=name.scrollWidth+suffix.getBoundingClientRect().width+glyph.getBoundingClientRect().width+6,agentName:name?.textContent,title:holder?.title,
       terminalKey:[...document.querySelectorAll('.pages > *')].at(-1)?.getAttribute('aria-keyshortcuts'),position:document.querySelector('.pages .position')?.textContent,links:[...document.querySelectorAll('.issue-event[href]')].map(n=>new URL(n.href).pathname),older:[...document.querySelectorAll('.pages > *')].at(-1)?.textContent,olderHref:[...document.querySelectorAll('.pages a')].find(n=>n.textContent==='Branch runs')?.getAttribute('href'),
       status:fact('Status').textContent+(fact('Status').nextElementSibling?.classList.contains('fact-reason')?fact('Status').nextElementSibling.textContent:''),reasonCount:[...side.querySelectorAll('.fact-reason')].filter(n=>n.textContent===${JSON.stringify(waitingReason)}).length,summaryReasons:[...side.querySelectorAll('.fact-reason')].filter(n=>n.textContent==='Milestone progress unavailable').length,body:document.querySelector('.issue-tab-body').textContent,
       reasonWhole:[...side.querySelectorAll('.fact-reason')].every(n=>{const r=document.createRange();r.selectNodeContents(n);return r.getBoundingClientRect().width<=n.clientWidth-parseFloat(getComputedStyle(n).paddingLeft)-parseFloat(getComputedStyle(n).paddingRight)+.5;}),page:document.documentElement.scrollWidth<=document.documentElement.clientWidth&&side.scrollWidth<=side.clientWidth,rows:rows.map(r=>r.getBoundingClientRect().height)};
     })()`);
     const context=JSON.stringify({name,agentMode,width,gutter,palette,tab,state});
     if(name==='agent')check(state.suffixWhole&&state.glyph&&(agentMode==='held'||agentMode==='running'?state.suffix.includes('live run'):/\d+m left/.test(state.suffix))&&(agentMode==='lease'||state.title.includes(agentMode))&&(!state.nameRoom||state.nameWhole),'Agent fact lease and run value whole '+context);
     if(name==='placement')check(state.keys&&(width<=1339?state.above:state.beside),'stacked facts precede the tab panel '+context);
     if(name==='window') {
      check(state.position==='41-50 of latest 50'&&state.links.length===10&&state.links[0]==='/runs/run-40'&&state.links.at(-1)==='/runs/run-49','Activity describes the capped window '+context);
      const href=new URL(state.olderHref,'http://test');check(state.terminalKey===null&&state.older==='Branch runs'&&href.pathname==='/runs'&&href.searchParams.get('repos')===issue.repo&&href.searchParams.get('ref')===issue.branch,'Activity window ends with honest branch navigation '+context);
     }
     if(name==='window'&&width===320&&palette==='auto'){await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowRight'});check(await client.evaluate(`location.pathname==='/issues/12154'&&new URLSearchParams(location.search).get('activity_page')==='3'`),'terminal arrow stays on the issue');}
     if(name==='reasons')check(state.reasonWhole&&state.status.includes(waitingReason)&&state.reasonCount===1&&state.summaryReasons===1&&!state.body.includes(waitingReason)&&(tab==='activity'||state.body.includes('full waiting detail')),'status and aggregate reasons have one fact home '+context);
     check(state.page&&state.rows.every(h=>h>=37),'detail fact row geometry '+context);
     results.push({name,agentMode,width,gutter,palette,tab,...state});
    }
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await writeFile(client.artifacts+'/detail-review-'+(only||'all')+'.json',JSON.stringify(results,null,2)+'\n');
 return results;
}
