import assert from 'node:assert/strict';
import {test} from 'node:test';
import {launch} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures} from './rule-assertions.mjs';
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
 await test('G4 observes the real Status From cell',async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/status','.effective-settings');await client.evaluate('screen.reading');
  const facts=await read();assert.ok(facts.messages.some(m=>m.kind==='setting-source'&&m.text==='observed'));
  assert.ok(ruleFailures(facts).some(f=>f.rule==='G4'&&f.kind==='setting-source'&&f.text==='observed'));
 });
 await test('G4 observes real run trigger facts',async()=>{
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/33333333?view=all','.run-head');await client.evaluate('screen.reading');
  const facts=await read();assert.ok(facts.messages.some(m=>m.kind==='run-trigger'&&m.text.includes('schedule nightly')));
  assert.ok(ruleFailures(facts).some(f=>f.rule==='G4'&&f.kind==='run-trigger'));
 });
} finally {await client.close();}
