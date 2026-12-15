import {check,launch} from './cdp.mjs';

export async function noticeHold() {
 const client=await launch({env:{OBERTH_UI_HOLD_RELEASE:'1',OBERTH_UI_HOLD_PHASE:'notice'},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/notice-hold'});
 try {
  await client.loaded('/runs?view=held','.lens-tabs');
  await client.evaluate('screen.reading');
  const state=await client.evaluate(`(async()=>{
   const counts=await (await fetch('/api/runs/counts?held=true&by_repo=true',{headers:{Authorization:'Bearer '+localStorage.getItem('oberth.token')}})).json();
   return {tab:document.querySelector('[aria-label="Run views"] .held').textContent,rows:[...document.querySelectorAll('.runs a.row')].map(n=>n.getAttribute('href')),counts};
  })()`);
  check(state.tab==='Held for a fix1'&&state.rows.length===1&&state.rows[0].includes('e'.repeat(32))&&state.counts.held===1,'unpicked notice hold missing from Held tab/count '+JSON.stringify(state));
  await client.loaded('/runs?view=running','.lens-tabs');
  await client.evaluate('screen.reading');
  const running=await client.evaluate(`({tab:document.querySelector('[aria-label="Run views"] .running').textContent,rows:document.querySelectorAll('.runs a.row').length})`);
  check(running.tab==='Running0'&&running.rows===0,'unpicked hold overlaps Running '+JSON.stringify(running));
  const reasons=[];
  for(const width of [1024,375,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs/'+'e'.repeat(32),'.log-line');
   await client.evaluate('screen.reading');
   const reason=await client.evaluate(`(()=>{
    const line=document.querySelector('.step-reason p'),range=document.createRange();range.selectNodeContents(line);
    line.scrollLeft=line.scrollWidth;const reachable=line.scrollWidth<=line.clientWidth||getComputedStyle(line).overflowX==='auto'&&line.scrollLeft>0;line.scrollLeft=0;
    return {text:line.textContent,lines:range.getClientRects().length,overflow:document.documentElement.scrollWidth>innerWidth,
     clipped:line.scrollWidth>line.clientWidth,reachable,rows:[...document.querySelectorAll('.steps a.row')].map(row=>row.getBoundingClientRect().height),
     status:document.querySelector('.step-status').textContent.trim()};
   })()`);
   check(/^held for a fix; no agent is waiting; ends \d{2}:\d{2}$/.test(reason.text)&&reason.lines===1&&!reason.overflow&&reason.reachable&&reason.rows.every(height=>height===36)&&reason.status.startsWith('held'),'offered hold reason must be whole on one line '+JSON.stringify({width,reason}));
   reasons.push({width,...reason});
  }
  await client.loaded('/runs/'+'e'.repeat(32),'.log-line');
  const participation=[];
  for(const width of [1024,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const geometry=await client.evaluate(`(async()=>{
    await screen.reading;const reasons=['held for a fix; no agent is waiting; ends 12:20','told lane@box 1 min ago','lane@box is on it, last action 1 min ago','lane@box session ended 12:01'];
    const values=[];for(const reason of reasons){screen.logStep.hold_reason=reason;screen.logHeader.replaceChildren(...stepHeader(screen.logStep,screen));const node=document.querySelector('.hold-participation'),style=getComputedStyle(node),range=document.createRange();range.selectNodeContents(node);values.push({text:node.textContent,height:node.getBoundingClientRect().height,line:parseFloat(style.lineHeight),textLines:range.getClientRects().length,whiteSpace:style.whiteSpace,overflow:document.documentElement.scrollWidth>innerWidth});}
    screen.logStep.hold_reason='';screen.logStep.status='passed';screen.holds=[];screen.run.held=false;screen.logHeader.replaceChildren(...stepHeader(screen.logStep,screen));return {values,ended:document.querySelectorAll('.hold-participation').length};
   })()`);
   check(geometry.ended===0&&geometry.values.every(v=>v.textLines===1&&v.whiteSpace==='nowrap'&&!v.overflow),'participation reason changed layout '+JSON.stringify({width,geometry}));
   participation.push({width,geometry});
  }
  return {held:state,running,reasons,participation};
 } finally {await client.close();}
}
