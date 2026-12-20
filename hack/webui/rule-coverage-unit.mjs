import assert from 'node:assert/strict';
import {test} from 'node:test';
import * as rules from './rule-assertions.mjs';

const facts=()=>({rows:[{}],regions:[{}],labels:Array.from({length:5},()=>({})),counts:[],targets:{rows:1,words:2,triggers:1,settings:1},scanned:{attributes:1},
 words:[{text:'failed',step:false},{text:'passed',step:true}],messages:[{kind:'run-reason'}]});
test('every matrix view has explicit nonempty measurement floors',()=>{
 assert.equal(typeof rules.ruleCoverage,'function');
 for(const path of ['/runs/22222222?view=all','/runs/22222222?view=running','/status','/issues?q=is:closed','/issues/42'])assert.deepEqual(rules.ruleCoverage(facts(),path),[]);
 for(const path of ['/runs?view=all','/repos?view=all']){
  const sample=facts();sample.counts=[{}];assert.deepEqual(rules.ruleCoverage(sample,path),[]);
  for(const counts of [[],[{},{}]])assert.ok(rules.ruleCoverage({...sample,counts},path).some(f=>f.measurement==='counts'&&f.view===path));
 }
});
test('renamed row, region, header, run, step and reason classes fail with the view',()=>{
 const path='/runs/22222222?view=all';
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

test('renamed Status source cells fail even if other messages remain',()=>{
 const sample=facts();sample.targets.settings=0;
 assert.ok(rules.ruleCoverage(sample,'/status').some(f=>f.measurement==='setting sources'));
});

test('repository rows without default-branch runs need no state words',()=>{
 const sample=facts();sample.rows=[];sample.words=[];sample.counts=[{}];
 sample.targets.words=0;
 assert.deepEqual(rules.ruleCoverage(sample,'/repos?view=all'),[]);
 assert.ok(rules.ruleCoverage(sample,'/runs?view=all').some(f=>f.measurement==='run words'));
});

test('production matrix requires open reason rows, real log sources and the held pill',()=>{
 const paths=['/status','/runs/22222222?view=all','/runs/23420001?view=all','/issues?q=is:in-progress','/issues/42?tab=activity'];
 const full={...facts(),states:{statsOpen:true,statsReasons:3,multiContainerSteps:1,longPods:1,heldPills:1,onlineLinks:1,agentEvents:1}};
 for(const path of paths)assert.deepEqual(rules.ruleCoverage(full,path,{production:true}),[]);
 for(const [path,key] of paths.flatMap(path=>path==='/status'?[['/status','statsOpen'],['/status','statsReasons']]:[[path,path.includes('22222222')?'multiContainerSteps':path.includes('23420001')?'heldPills':path.includes('/42')?'agentEvents':'onlineLinks']])){
  const sample={...full,states:{...full.states,[key]:0}};
  assert.ok(rules.ruleCoverage(sample,path,{production:true}).length,path+' '+key);
 }
 assert.ok(rules.ruleCoverage({...full,states:{...full.states,longPods:0}},paths[1],{production:true}).length);
});
