import assert from 'node:assert/strict';
import {test} from 'node:test';
import {launch} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures,ruleCoverage} from './rule-assertions.mjs';
import {headerLabel} from './header-labels.mjs';

const client=await launch();
const read=()=>client.evaluate('('+ruleGeometry.toString()+')(undefined,'+headerLabel.toString()+')');
try {
 for(const [name,path,change,attribute] of [
  ['Status title','/status',`document.querySelector('.fact-value').title='upstream · SHA256:fixture'`,'title'],
  ['Status body text','/status',`const n=document.createElement('p');n.textContent='Bearer abcdefghijklmnop';main.append(n)`,'text'],
  ['Issue accessible name','/issues/42',`document.querySelector('.page-fact').setAttribute('aria-label','key SHA256:fixture')`,'aria-label'],
  ['hidden session text','/status',`const n=document.createElement('p');n.hidden=true;n.textContent=localStorage.getItem('oberth.token');main.append(n)`,'DOM'],
  ['session attribute','/issues/42',`main.setAttribute('data-session-proof',localStorage.getItem('oberth.token'))`,'DOM'],
  ['session input value','/status',`const n=document.createElement('input');n.value=localStorage.getItem('oberth.token');main.append(n)`,'value'],
 ])await test('G8 whole-page '+name,async()=>{
  await client.loaded(path,'#main');await client.evaluate('screen.reading');
  assert.equal((await read()).exposures.length,0);
  await client.evaluate('(()=>{'+change+'})()');const facts=await read();
  assert.ok(facts.exposures.some(f=>f.attribute===attribute),name);
  assert.ok(!JSON.stringify(facts).includes(client.token),'credential must not be copied into facts');
 });
 await test('G8 lowercase image digests remain valid',async()=>{
  await client.loaded('/status','.server-facts');await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('.fact-value').title='image sha256:abcdef'`);
  assert.equal((await read()).exposures.length,0);
 });
 for(const [path,selector] of [['/runs/22222222?view=all','.terminal pre'],['/issues/42','.issue-body']])await test('G8 user text is out of fingerprint scope: '+selector,async()=>{
  await client.loaded(path,selector);await client.evaluate('screen.reading');
  await client.evaluate(`const sample=document.createElement('pre');sample.id='user-text-control';sample.textContent='ED25519 key fingerprint is SHA256:fixture';sample.title=sample.textContent;
   const host=document.createElement('div');host.className=${JSON.stringify(selector.includes('terminal')?'terminal':'issue-body')};host.append(sample);main.append(host);`);
  assert.equal((await read()).exposures.length,0,'user-authored fingerprint is allowed');
  await client.evaluate(`document.querySelector('#user-text-control').textContent=localStorage.getItem('oberth.token')`);
  const facts=await read();assert.ok(facts.exposures.some(f=>f.kind==='session'),'session credential is never allowed in user text');
  assert.ok(!JSON.stringify(facts).includes(client.token));
 });
 await test('G4 observes the real Status From cell',async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/status','.effective-settings');await client.evaluate('screen.reading');
  const facts=await read();assert.ok(facts.messages.some(m=>m.kind==='setting-source'&&m.text==='observed'));
  assert.ok(!ruleFailures(facts).some(f=>f.rule==='G4'&&f.kind==='setting-source'));
  await client.evaluate(`for(const node of document.querySelectorAll('.effective-settings .muted'))node.style.cssText='display:inline-block;max-width:2ch;white-space:nowrap;overflow:hidden;text-overflow:clip'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='setting-source'&&f.text==='observed'));
  await client.evaluate(`for(const node of document.querySelectorAll('.effective-settings .muted'))node.removeAttribute('style')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='setting-source'));
 });
 await test('G4 observes real run trigger facts',async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/33333333?view=all','.run-head');await client.evaluate('screen.reading');
  const facts=await read();assert.ok(facts.messages.some(m=>m.kind==='run-trigger'&&m.text.includes('schedule nightly')));
  assert.ok(!ruleFailures(facts).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
  await client.evaluate(`document.querySelector('.run-trigger').style.cssText='display:inline-block;max-width:6ch;white-space:nowrap;overflow:hidden;text-overflow:clip'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
  await client.evaluate(`document.querySelector('.run-trigger').removeAttribute('style')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
 });
 await test('G5 rendered issue labels share the Agent name',async()=>{
  await client.loaded('/issues/42','.issue');await client.evaluate('screen.reading');
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'));
  await client.evaluate(`([...document.querySelectorAll('.issue .page-fact > :first-child')].find(node=>node.textContent==='Agent')).textContent='Holder'`);
  assert.ok(ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'));
  await client.evaluate(`for(const node of document.querySelectorAll('.issue .field-key,.issue .page-fact > :first-child,.issue .activity-title'))node.textContent=node.textContent.replace(/\\b(?:holders?|assignees?|accounts?)\\b/gi,word=>word.toLowerCase().endsWith('s')?'Agents':'Agent')`);
  assert.ok(!ruleFailures(await read()).some(f=>f.rule==='G5'&&f.canonical==='Agent'),'canonical labels clear their finding');
 });
 await test('repository API rows without latest default-branch runs satisfy coverage',async()=>{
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
 });
 for(const [name,path,change] of [
  ['rows','/issues/42',`for(const n of document.querySelectorAll('.row'))n.classList.remove('row')`],
  ['run words','/runs/22222222?view=all',`document.querySelector('.run-head .state').classList.remove('state')`],
  ['step words','/runs/22222222?view=all',`for(const n of document.querySelectorAll('.steps,.log')){n.classList.remove('steps');n.classList.remove('log');}`],
  ['run reasons','/runs/22222222?view=all',`for(const n of document.querySelectorAll('.summary-text,.reason,.run-notice,.step-reason'))n.className='renamed-reason'`],
  ['labels','/runs/22222222?view=all',`document.querySelector('header').replaceChildren()`],
  ['counts','/runs?view=all',`document.querySelector('[aria-label="Run views"]').setAttribute('aria-label','Renamed views')`],
  ['setting sources','/status',`for(const n of document.querySelectorAll('.effective-settings .muted'))n.classList.remove('muted')`],
  ['G8 attributes','/issues/42',`for(const n of document.querySelectorAll('[title],[aria-label]')){n.removeAttribute('title');n.removeAttribute('aria-label');}`],
 ])await test('coverage class-removal control: '+name,async()=>{
  await client.loaded(path,'#main');await client.evaluate('screen.reading');
  assert.deepEqual(ruleCoverage(await read(),path),[],'unmodified view has real measurements');
  await client.evaluate('(()=>{'+change+'})()');
  assert.ok(ruleCoverage(await read(),path).some(f=>f.measurement===name&&f.view===path));
 });
} finally {await client.close();}
