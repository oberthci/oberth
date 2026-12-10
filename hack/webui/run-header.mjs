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
  const resume=await client.evaluate(`(()=>{const advisory='Fix locally; push with -o oberth.resume=1 to try failed steps. Assisted; finish with a full unassisted run.';const toolbar=runActions({controller:new AbortController()}, {id:'22222222',status:'failed',repo:'origin/team/api',ref:'refs/heads/fix',advisory}, [], []);document.querySelector('main .toolbar').replaceWith(toolbar);return {overflow:document.documentElement.scrollWidth>innerWidth,text:toolbar.textContent,rows:[...document.querySelectorAll('.run-fact')].map(row=>row.getBoundingClientRect().height)};})()`);
  check(!resume.overflow&&resume.text.includes('-o oberth.resume=1')&&resume.rows.every(height=>height===37),'resume advice overflowed or changed run rows '+JSON.stringify({width,theme,resume}));
  results.push({width,theme,...metrics,resume});
 }
 const bound=await client.evaluate(`(()=>{const run={id:'12345678',repo:'origin/team/api',ref:'main',passed:3,failed:1,step_count:5,steps_planned_exact:false};return runFacts(run,h('div')).map(node=>node.textContent).join(' ');})()`);
 check(bound.includes('3/>=5 passed'),'inexact step total lost its lower bound');
 results.push(...await stepReasons(client));
 return results;
}
