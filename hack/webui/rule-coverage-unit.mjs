import assert from 'node:assert/strict';
import {test} from 'node:test';
import * as rules from './rule-assertions.mjs';

const facts=()=>({rows:[{}],regions:[{}],labels:Array.from({length:5},()=>({})),targets:{rows:1,words:2,triggers:1},scanned:{attributes:1},
 words:[{text:'failed',step:false},{text:'passed',step:true}],messages:[{kind:'run-reason'}]});
test('renamed row, region, header, run, step and reason classes fail with the view',()=>{
 const path='/runs/22222222';
 for(const view of [path,'/status','/issues/42'])assert.deepEqual(rules.ruleCoverage(facts(),view),[]);
 for(const [measurement,change] of [
  ['G8 attributes',f=>{f.scanned.attributes=0;}],
  ['run trigger targets',f=>{f.targets.triggers=0;}],
  ['rows',f=>{f.rows=[];f.targets.rows=0;}],['regions',f=>{f.regions=[];}],['labels',f=>{f.labels=f.labels.slice(0,4);}],
  ['run words',f=>{f.words=f.words.filter(w=>w.step);}],['step words',f=>{f.words=f.words.filter(w=>!w.step);}],
  ['run reasons',f=>{f.messages=[{kind:'message',text:'failed'},{kind:'notice',text:'Request refused'}];}],
 ]){const sample=facts();change(sample);assert.ok(rules.ruleCoverage(sample,path).some(f=>f.measurement===measurement&&f.view===path),measurement);}
});
test('held runs need a reason; a passing run can have none',()=>{
 const sample=facts();sample.messages=[];sample.words[0].text='held';
 assert.ok(rules.ruleCoverage(sample,'/runs/dddddddd').some(f=>f.measurement==='run reasons'));
 sample.words[0].text='passed';assert.deepEqual(rules.ruleCoverage(sample,'/runs/11111111'),[]);
});
