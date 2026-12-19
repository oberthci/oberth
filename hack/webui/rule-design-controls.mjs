import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {test} from 'node:test';
import {launch} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleCoverage,ruleFailures} from './rule-assertions.mjs';
import {headerLabel} from './header-labels.mjs';

// Read the renderers in the tree being tested; no delivered branch is required.
const source=(await Promise.all(['run.js','run-views.js'].map(name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8')))).join('\n');
const client=await launch(),path='/runs/22222222?view=all';
const read=()=>client.evaluate('('+ruleGeometry.toString()+')(undefined,'+headerLabel.toString()+')');
const paint=async()=>{
 await client.loaded(path,'.run-head');await client.evaluate('screen.reading');
 await client.evaluate(`(()=>{
  const render=new Function(${JSON.stringify(source+';return {stepRows,stepHeader,runNotice,runFacts};')})();
  const steps=['failed','held','skipped','passed'].map((status,i)=>({status,name:'Step '+i,plan_path:'step-'+i,display_reason:status==='failed'?'exit 1':'',started_at:i===3?'2026-11-16T20:20:00Z':undefined}));
  const pane=document.querySelector('.log');main.append(pane);
  document.querySelector('.steps').replaceChildren(...render.stepRows({},steps,'/api/runs/22222222',pane));
  pane.replaceChildren(...render.stepHeader(steps[2]));
  for(const node of document.querySelectorAll('.summary-text,.run-fact,.run-notice,.run-trigger'))node.remove();
  document.querySelector('.run-head').append(render.runFacts({id:screen.run.id,trigger:'push',step_count:4}),render.runNotice({status:'failed',display_reason:'Input refused'}));
 })()`);
};
try {
 await test('tree renderers satisfy step, reason and trigger floors',async()=>{
  await paint();const facts=await read();assert.deepEqual(ruleCoverage(facts,path),[]);
  assert.ok(facts.words.some(w=>w.step&&w.text==='skipped'));
  assert.ok(facts.words.some(w=>w.selector.startsWith('step-icon')&&w.text==='held'));
  assert.ok(facts.words.some(w=>w.selector==='step-status'&&w.text==='skipped'),'duration is excluded from the status word');
  assert.equal(ruleFailures(facts).filter(f=>f.rule==='G3').length,0);
  assert.ok(facts.messages.some(m=>m.selector.includes('run-notice')&&m.kind==='run-reason'));
  assert.ok(facts.messages.some(m=>m.selector==='step-reason'&&m.kind==='run-reason'));
  await client.evaluate(`for(const node of document.querySelectorAll('.run-trigger'))node.hidden=true`);
  assert.equal((await read()).targets.triggers,1);assert.deepEqual(ruleCoverage(await read(),path),[]);
 });
 for(const [name,change] of [
  ['step words',`for(const n of document.querySelectorAll('.step-icon,.step-status'))n.className='renamed'`],
  ['run reasons',`for(const n of document.querySelectorAll('.run-notice,.step-reason'))n.className='renamed'`],
  ['run trigger targets',`for(const node of document.querySelectorAll('.run-trigger'))node.className='renamed'`],
 ])await test('actual design A class-removal control: '+name,async()=>{
  await paint();assert.deepEqual(ruleCoverage(await read(),path),[]);
  await client.evaluate(change);assert.ok(ruleCoverage(await read(),path).some(f=>f.measurement===name));
 });
} finally {await client.close();}
