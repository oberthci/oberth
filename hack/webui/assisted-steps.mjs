import {check} from './cdp.mjs';

export async function assistedSteps(client) {
 await client.loaded('/runs/22222222', '.steps .row');
 const results=[];
 for(const theme of ['light','dark','mono','color']) {
  await client.evaluate(`document.documentElement.dataset.theme=${JSON.stringify(theme)}`);
  const rows=await client.evaluate(`(()=>{
   const steps=[{plan_path:'build',name:'build',status:'passed',credential_intent:true,assist_count:3},
    {plan_path:'',name:'root',status:'failed',assist_count:2},{plan_path:'build/child',name:'build',status:'passed',assist_count:0},
    {plan_path:'plain',name:'plain',status:'passed'}];
   const probe=h('div',{class:'steps'});probe.append(...stepRows({},steps,'',null));document.body.append(probe);
   const value=Array.from(probe.querySelectorAll('.row')).map(row=>{
    const mark=row.querySelector('.assist-mark'),svg=mark?.querySelector('svg'),path=svg?.querySelector('path');
    return {key:row.dataset.key,columns:row.children.length,height:row.getBoundingClientRect().height,
     count:mark?.title||'',label:mark?.getAttribute('aria-label')||'',secret:Boolean(row.querySelector('.secret')),
     status:row.querySelector('.state').textContent.trim(),marksInSlot:row.children[2].querySelectorAll('.assist-mark').length,
     colour:mark?getComputedStyle(mark).color:null,fill:path?getComputedStyle(path).fill:null,
     size:svg?[svg.getBoundingClientRect().width,svg.getBoundingClientRect().height]:null,
     path:path?.getAttribute('d')||'',glyphs:row.querySelectorAll('.assist-mark').length};
   });probe.remove();return value;
  })()`);
  check(rows.map(row=>row.count).join('|')==='assisted ×3|assisted ×2||','wrong per-step assistance counts '+JSON.stringify({theme,rows}));
  check(rows.every(row=>row.columns===4&&row.height===37)&&rows[0].secret&&rows[0].marksInSlot===1,'assistance changed the step layout or secret mark '+JSON.stringify({theme,rows}));
  check(rows.map(row=>row.status).join('|')==='passed|failed|passed|passed'&&rows.map(row=>row.glyphs).join('|')==='1|1|0|0','assistance changed statuses or marked zero cycles '+JSON.stringify({theme,rows}));
  for(const row of rows.filter(row=>row.glyphs)) {
   const rgb=row.colour.match(/[\d.]+/g).slice(0,3).map(Number);
   check(row.label===row.count&&row.path&&row.fill===row.colour&&row.size.every(size=>size===11)&&rgb[0]>rgb[2]&&rgb[1]>rgb[2],'wrench is not tiny, yellow and labelled '+JSON.stringify({theme,row}));
  }
  results.push({theme,rows});
 }
 return results;
}
