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
  check(metrics.rows.every(row=>row.height===37&&row.space==='nowrap')&&metrics.detail.includes('Object ID:')&&!metrics.detail.includes('Run ID:')&&!metrics.detail.includes('Other runs of this ref')&&!metrics.detail.includes('Commit ID:')&&!metrics.detail.includes('Started:'),'run facts/detail lost '+JSON.stringify(metrics));
  await tallerDraw(client,{width,theme,path:'/runs/22222222'});
  const resume=await client.evaluate(`(()=>{const advisory='Fix locally; push with -o oberth.resume=1 to try failed steps. Assisted; finish with a full unassisted run.';const toolbar=runActions({controller:new AbortController()}, {id:'22222222',status:'failed',repo:'origin/team/api',ref:'refs/heads/fix',advisory}, [], []);document.querySelector('main .toolbar').replaceWith(toolbar);return {overflow:document.documentElement.scrollWidth>innerWidth,text:toolbar.textContent,rows:[...document.querySelectorAll('.run-fact')].map(row=>row.getBoundingClientRect().height)};})()`);
  check(!resume.overflow&&resume.text.includes('-o oberth.resume=1')&&resume.rows.every(height=>height===37),'resume advice overflowed or changed run rows '+JSON.stringify({width,theme,resume}));
  results.push({width,theme,...metrics,resume});
 }
 await client.loaded('/runs/22222222','.run-identity');
 await client.evaluate(`document.querySelector('.run-branch').click()`);
 const branch=await client.evaluate(`(async()=>{await screen.reading;return {path:location.pathname,repo:new URLSearchParams(location.search).get('repo'),ref:new URLSearchParams(location.search).get('ref')};})()`);
 check(branch.path==='/runs'&&branch.repo==='origin/team/api'&&branch.ref==='refs/heads/fix-login','run branch link did not select branch runs '+JSON.stringify(branch));
 const bound=await client.evaluate(`(()=>{const run={id:'12345678',repo:'origin/team/api',ref:'main',passed:3,failed:1,step_count:5,steps_planned_exact:false};return runFacts(run,h('div')).map(node=>node.textContent).join(' ');})()`);
 check(!bound.includes('Steps')&&!bound.includes('passed'),'step counts repeated in side facts');
 const identity=await client.evaluate(`(()=>{const run={id:'12345678',repo:'origin/team/api',ref:'refs/heads/fix-login',commit_sha:'0123456789'.repeat(4),display_reason:'test failed: exit 2',failure:{failed_step_name:'test'}};const node=h('div',{},runHeader(run));const facts=h('div',{},runFacts(run,h('div')));return {repo:node.querySelector('.run-repo').getAttribute('href'),ref:node.querySelector('.run-branch').getAttribute('href'),reason:node.querySelector('.run-reason .summary-text').textContent,commit:[...facts.querySelectorAll('.run-fact')].find(row=>row.textContent.startsWith('Commit')).lastChild.textContent,title:[...facts.querySelectorAll('.run-fact')].find(row=>row.textContent.startsWith('Commit')).lastChild.title};})()`);
 check(identity.repo.startsWith('/runs?repo=origin%2Fteam%2Fapi')&&identity.ref.startsWith('/runs?repo=origin%2Fteam%2Fapi&ref=refs%2Fheads%2Ffix-login')&&identity.reason==='test failed: exit 2'&&identity.commit==='012345678901'&&identity.title.length===40,'run header facts are repeated or not linked '+JSON.stringify(identity));
 results.push(...await stepReasons(client));
 return results;
}
