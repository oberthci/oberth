import assert from 'node:assert/strict';
import {test} from 'node:test';
import * as rules from './rule-assertions.mjs';

const facts=()=>({rows:[{}],regions:[{}],labels:Array.from({length:5},()=>({})),counts:[],
 words:[{text:'failed',step:false},{text:'passed',step:true}],messages:[{kind:'run-reason'}]});
test('every matrix view has explicit nonempty measurement floors',()=>{
 assert.equal(typeof rules.ruleCoverage,'function');
 for(const path of ['/runs/22222222?view=all','/runs/22222222?view=running','/status','/issues?view=merged','/issues/42'])assert.deepEqual(rules.ruleCoverage(facts(),path),[]);
 for(const path of ['/runs?view=all','/repos?view=all']){
  const sample=facts();sample.counts=[{}];assert.deepEqual(rules.ruleCoverage(sample,path),[]);
  for(const counts of [[],[{},{}]])assert.ok(rules.ruleCoverage({...sample,counts},path).some(f=>f.measurement==='counts'&&f.view===path));
 }
});
test('renamed row, region, header, run, step and reason classes fail with the view',()=>{
 const path='/runs/22222222?view=all';
 for(const [measurement,change] of [
  ['rows',f=>{f.rows=[];}],['regions',f=>{f.regions=[];}],['labels',f=>{f.labels=f.labels.slice(0,4);}],
  ['run words',f=>{f.words=f.words.filter(w=>w.step);}],['step words',f=>{f.words=f.words.filter(w=>!w.step);}],
  ['run reasons',f=>{f.messages=[{kind:'message',text:'failed'},{kind:'notice',text:'Request refused'}];}],
 ]){const sample=facts();change(sample);assert.ok(rules.ruleCoverage(sample,path).some(f=>f.measurement===measurement&&f.view===path),measurement);}
});
test('held runs need a reason; a passing run can have none',()=>{
 const sample=facts();sample.messages=[];sample.words[0].text='held';
 assert.ok(rules.ruleCoverage(sample,'/runs/dddddddd').some(f=>f.measurement==='run reasons'));
 sample.words[0].text='passed';assert.deepEqual(rules.ruleCoverage(sample,'/runs/11111111'),[]);
});
