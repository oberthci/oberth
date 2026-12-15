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
    return {text:line.textContent,lines:range.getClientRects().length,overflow:document.documentElement.scrollWidth>innerWidth,
     clipped:line.scrollWidth>line.clientWidth,rows:[...document.querySelectorAll('.steps a.row')].map(row=>row.getBoundingClientRect().height),
     status:document.querySelector('.step-status').textContent.trim()};
   })()`);
   check(reason.text==='held; not picked up yet, 5 min left'&&reason.lines===1&&!reason.overflow&&!reason.clipped&&reason.rows.every(height=>height===36)&&reason.status.startsWith('held'),'offered hold reason must be whole on one line '+JSON.stringify({width,reason}));
   reasons.push({width,...reason});
  }
  return {held:state,running,reasons};
 } finally {await client.close();}
}
