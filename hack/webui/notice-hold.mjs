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
  return {held:state,running};
 } finally {await client.close();}
}
