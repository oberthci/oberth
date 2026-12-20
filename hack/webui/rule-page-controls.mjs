import assert from 'node:assert/strict';
import {test} from 'node:test';
import {launch} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures,ruleCoverage} from './rule-assertions.mjs';
import {ruleLayout} from './rule-layout.mjs';
import {headerLabel} from './header-labels.mjs';
import {runsDirectly} from './removal-controls.mjs';

let client;
const read=()=>client.evaluate('('+ruleGeometry.toString()+')(undefined,'+headerLabel.toString()+')');
// Each control injects its change into the page at run time; none has a source target.
export const controls=[
 {name:'G4 reads opened production stats reason rows',inject:'dom',run:async()=>{
  await client.loaded('/status?since=24h','.stats-details');await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('.stats-details').open=true`);await client.evaluate('screen.reading');
  assert.ok((await read()).messages.some(m=>m.text==='before hold: failed before starting'));
  await client.evaluate(`document.querySelector('.stats-reason > span').style.cssText='max-width:20px;overflow:hidden;text-overflow:clip'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G4'&&f.text==='before hold: failed before starting'));
  await client.evaluate(`document.querySelector('.stats-reason > span').removeAttribute('style')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.text==='before hold: failed before starting'));
 }},
 {name:'G5 counts hidden online Agent duplicates and reads holder Activity',inject:'dom',run:async()=>{
  await client.loaded('/issues?q=is:open','.issues');await client.evaluate('screen.reading');
  assert.ok(!ruleFailures(await read()).some(f=>f.kind==='duplicate-agents'));
  await client.evaluate(`const duplicate=document.querySelector('a[href*="agents=online"]').cloneNode(true);duplicate.hidden=true;main.append(duplicate)`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G5'&&f.kind==='duplicate-agents'));
  await client.loaded('/issues/42?tab=activity','.issue-event');await client.evaluate('screen.reading');
  assert.ok(!ruleFailures(await read()).some(f=>f.canonical==='Agent'));
  await client.evaluate(`document.querySelector('.issue-event[data-kind="holder"] .activity-name').textContent='Holder: editor'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'));
 }},
 ...[
  ['/status?since=24h',`document.querySelector('.stats-details').open=false`,'opened stats'],
  ['/runs/22222222?view=all',`for(const step of screen.run.steps)step.logs=[]`,'multiple log containers'],
  ['/runs/22222222?view=all',`for(const step of screen.run.steps)for(const attempt of step.attempts||[])attempt.pod_name='pod'`,'real pod names'],
  ['/runs/23420001?view=all',`document.querySelector('.run-head .held').classList.remove('held')`,'held run pill'],
 ].map(([path,change,measurement])=>({name:'production-state removal: '+measurement,inject:change,run:async()=>{
  await client.loaded(path,'#main');await client.evaluate('screen.reading');
  if(path.startsWith('/status')){await client.evaluate(`document.querySelector('.stats-details').open=true`);await client.evaluate('screen.reading');}
  assert.deepEqual(ruleCoverage(await read(),path,{production:true}),[]);
  await client.evaluate('(()=>{'+change+'})()');
  assert.ok(ruleCoverage(await read(),path,{production:true}).some(f=>f.measurement===measurement));
 }})),
 {name:'G5 reads Agent Activity hover titles',inject:'dom',run:async()=>{
  await client.loaded('/issues/42?tab=activity','.issue-event');await client.evaluate('screen.reading');
  assert.ok(!ruleFailures(await read()).some(f=>f.canonical==='Agent'));
  const title=await client.evaluate(`document.querySelector('.issue-event[data-kind="holder"]').title`);
  await client.evaluate(`document.querySelector('.issue-event[data-kind="holder"]').title='holder · Agent: editor'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'));
  await client.evaluate(`document.querySelector('.issue-event[data-kind="holder"]').title=${JSON.stringify(title)}`);
  assert.ok(!ruleFailures(await read()).some(f=>f.canonical==='Agent'));
 }},
 {name:'G4 detects a status chip clipped by its ancestor panel',inject:'dom',run:async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues/42?tab=activity','.issue');await client.evaluate('screen.reading');
  await client.evaluate(`(()=>{const panel=document.createElement('div'),chip=workChip('released');panel.style.cssText='width:120px;overflow:hidden';panel.id='chip-control';panel.append(chip);main.append(panel);})()`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='status-chip'));
  await client.evaluate(`document.querySelector('#chip-control').style.width='20px'`);
  await assert.rejects(ruleLayout(client,{path:'/issues/42?tab=activity',width:320}),/UI layout rules/);
  await client.evaluate(`document.querySelector('#chip-control').style.width='120px'`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='status-chip'));
 }},
 ...[
  ['Status title','/status',`document.querySelector('.fact-value').title='upstream · SHA256:fixture'`,'title'],
  ['Status body text','/status',`const n=document.createElement('p');n.textContent='Bearer abcdefghijklmnop';main.append(n)`,'text'],
  ['Issue accessible name','/issues/42',`document.querySelector('.page-fact').setAttribute('aria-label','key SHA256:fixture')`,'aria-label'],
  ['hidden session text','/status',`const n=document.createElement('p');n.hidden=true;n.textContent=localStorage.getItem('oberth.token');main.append(n)`,'DOM'],
  ['session attribute','/issues/42',`main.setAttribute('data-session-proof',localStorage.getItem('oberth.token'))`,'DOM'],
  ['session input value','/status',`const n=document.createElement('input');n.value=localStorage.getItem('oberth.token');main.append(n)`,'value'],
 ].map(([name,path,change,attribute])=>({name:'G8 whole-page '+name,inject:change,run:async()=>{
  await client.loaded(path,'#main');await client.evaluate('screen.reading');
  assert.equal((await read()).exposures.length,0);
  await client.evaluate('(()=>{'+change+'})()');const facts=await read();
  assert.ok(facts.exposures.some(f=>f.attribute===attribute),name);
  assert.ok(!JSON.stringify(facts).includes(client.token),'credential must not be copied into facts');
 }})),
 {name:'G8 lowercase image digests remain valid',inject:'dom',run:async()=>{
  await client.loaded('/status','.server-facts');await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('.fact-value').title='image sha256:abcdef'`);
  assert.equal((await read()).exposures.length,0);
 }},
 ...[['/runs/22222222?view=all','.terminal pre'],['/issues/42','.issue-body']].map(([path,selector])=>({name:'G8 user text is out of fingerprint scope: '+selector,inject:'dom',run:async()=>{
  await client.loaded(path,selector);await client.evaluate('screen.reading');
  await client.evaluate(`const sample=document.createElement('pre');sample.id='user-text-control';sample.textContent='ED25519 key fingerprint is SHA256:fixture';sample.title=sample.textContent;
   const host=document.createElement('div');host.className=${JSON.stringify(selector.includes('terminal')?'terminal':'issue-body')};host.append(sample);main.append(host);`);
  assert.equal((await read()).exposures.length,0,'user-authored fingerprint is allowed');
  await client.evaluate(`document.querySelector('#user-text-control').textContent=localStorage.getItem('oberth.token')`);
  const facts=await read();assert.ok(facts.exposures.some(f=>f.kind==='session'),'session credential is never allowed in user text');
  assert.ok(!JSON.stringify(facts).includes(client.token));
 }})),
 {name:'G4 observes the real Status From cell',inject:'dom',run:async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/status','.effective-settings');await client.evaluate('screen.reading');
  const facts=await read();assert.ok(facts.messages.some(m=>m.kind==='setting-source'&&m.text==='observed'));
  assert.ok(!ruleFailures(facts).some(f=>f.rule==='G4'&&f.kind==='setting-source'));
  await client.evaluate(`for(const node of document.querySelectorAll('.effective-settings .muted'))node.style.cssText='display:inline-block;max-width:2ch;white-space:nowrap;overflow:hidden;text-overflow:clip'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='setting-source'&&f.text==='observed'));
  await client.evaluate(`for(const node of document.querySelectorAll('.effective-settings .muted'))node.removeAttribute('style')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='setting-source'));
 }},
 {name:'G4 observes real run trigger facts',inject:'dom',run:async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/33333333?view=all','.run-head');await client.evaluate('screen.reading');
  const facts=await read();assert.ok(facts.messages.some(m=>m.kind==='run-trigger'&&m.text.includes('schedule nightly')));
  assert.ok(!ruleFailures(facts).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
  await client.evaluate(`document.querySelector('.run-trigger').style.cssText='display:inline-block;max-width:6ch;white-space:nowrap;overflow:hidden;text-overflow:clip'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
  await client.evaluate(`document.querySelector('.run-trigger').removeAttribute('style')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
 }},
 {name:'G5 rendered issue labels share the Agent name',inject:'dom',run:async()=>{
  await client.loaded('/issues/42','.issue');await client.evaluate('screen.reading');
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'));
  await client.evaluate(`([...document.querySelectorAll('.issue .page-fact > :first-child')].find(node=>node.textContent==='Agent')).textContent='Holder'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'));
  await client.evaluate(`for(const node of document.querySelectorAll('.issue .field-key,.issue .page-fact > :first-child,.issue .activity-title'))node.textContent=node.textContent.replace(/\\b(?:holders?|assignees?|accounts?)\\b/gi,word=>word.toLowerCase().endsWith('s')?'Agents':'Agent')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'),'canonical labels clear their finding');
 }},
 {name:'repository API rows without latest default-branch runs satisfy coverage',inject:'dom',run:async()=>{
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   const repoFetch=fetch;window.fetch=async(path,options)=>{
    const response=await repoFetch(path,options);if(new URL(path,location.href).pathname!=='/api/repos'||!response.ok)return response;
    const page=await response.json();for(const repo of page.repositories){delete repo.latest_run;repo.last_run_reason='No run on default branch.';}
    return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
   };`});
  try {
   const path='/repos?view=attention';await client.loaded(path,'.repos a.row');await client.evaluate('screen.reading');
   const facts=await read();assert.equal(facts.targets.words,0);assert.ok(facts.targets.rows>0);assert.deepEqual(ruleCoverage(facts,path),[]);
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }},
 ...[
  ['rows','/issues/42',`for(const n of document.querySelectorAll('.row'))n.classList.remove('row')`],
  ['run words','/runs/22222222?view=all',`document.querySelector('.run-head .state').classList.remove('state')`],
  ['step words','/runs/22222222?view=all',`for(const n of document.querySelectorAll('.steps,.log')){n.classList.remove('steps');n.classList.remove('log');}`],
  ['run reasons','/runs/22222222?view=all',`for(const n of document.querySelectorAll('.summary-text,.reason,.run-notice,.step-reason'))n.className='renamed-reason'`],
  ['labels','/runs/22222222?view=all',`document.querySelector('header').replaceChildren()`],
  ['counts','/runs?view=all',`document.querySelector('[aria-label="Run views"]').setAttribute('aria-label','Renamed views')`],
  ['setting sources','/status',`for(const n of document.querySelectorAll('.effective-settings .muted'))n.classList.remove('muted')`],
  ['G8 attributes','/issues/42',`for(const n of document.querySelectorAll('[title],[aria-label]')){n.removeAttribute('title');n.removeAttribute('aria-label');}`],
 ].map(([name,path,change])=>({name:'coverage class-removal control: '+name,inject:change,run:async()=>{
  await client.loaded(path,'#main');await client.evaluate('screen.reading');
  assert.deepEqual(ruleCoverage(await read(),path),[],'unmodified view has real measurements');
  await client.evaluate('(()=>{'+change+'})()');
  assert.ok(ruleCoverage(await read(),path).some(f=>f.measurement===name&&f.view===path));
 }})),
];
if(runsDirectly(import.meta.url)){
 client=await launch();
 try {for(const control of controls)await test(control.name,control.run);} finally {await client.close();}
}
