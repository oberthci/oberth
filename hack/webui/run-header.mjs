import {check} from './cdp.mjs';
import {tallerDraw} from './one-line-rows.mjs';
import {stepReasons} from './step-reasons.mjs';
export async function runHeader(client) {
 const results=[];
 for(const width of [1440,1100,400,320])for(const theme of ['light','dark','mono','color']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/22222222','.run-identity');
  await client.evaluate(`theme(${JSON.stringify(theme)})`);
  const metrics=await client.evaluate(`({overflow:document.documentElement.scrollWidth>innerWidth,text:document.querySelector('.run-identity').textContent,rows:[...document.querySelectorAll('.run-fact')].map(row=>({height:row.getBoundingClientRect().height,space:getComputedStyle(row).whiteSpace})),detail:document.querySelector('.run-meta').textContent})`);
  check(!metrics.overflow&&metrics.text.includes('api')&&metrics.text.includes('fix-login')&&metrics.text.includes('failed'),'identity header lost repo/ref/status '+JSON.stringify({width,theme,metrics}));
  check(metrics.rows.every(row=>row.height===37&&row.space==='nowrap')&&metrics.detail.includes('Run ID:')&&metrics.detail.includes('Other runs of this ref'),'run facts/detail lost '+JSON.stringify(metrics));
  await tallerDraw(client,{width,theme,path:'/runs/22222222'});
  results.push({width,theme,...metrics});
 }
 const bound=await client.evaluate(`(()=>{const run={id:'12345678',repo:'origin/team/api',ref:'main',passed:3,failed:1,step_count:5,steps_planned_exact:false};return runFacts(run,h('div')).map(node=>node.textContent).join(' ');})()`);
 check(bound.includes('3/>=5 passed'),'inexact step total lost its lower bound');
 results.push(...await stepReasons(client));
 return results;
}
