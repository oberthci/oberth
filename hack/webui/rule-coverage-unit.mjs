import assert from 'node:assert/strict';
import {test} from 'node:test';
import * as rules from './rule-assertions.mjs';

const facts=()=>({rows:[{}],regions:[{}],labels:Array.from({length:5},()=>({})),counts:[],targets:{rows:1,words:2,triggers:1,settings:1},scanned:{elements:1,attributes:1,text:true},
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
  ['G8 elements',f=>{f.scanned.elements=0;}],['G8 attributes',f=>{f.scanned.attributes=0;}],['G8 text scans',f=>{f.scanned.text=false;}],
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

test('hidden narrow rows and repository status cells still have measured targets',()=>{
 const sample=facts();sample.rows=[];sample.words=[];sample.counts=[{}];
 assert.deepEqual(rules.ruleCoverage(sample,'/repos?view=all'),[]);
 sample.targets.words=0;assert.ok(rules.ruleCoverage(sample,'/repos?view=all').some(f=>f.measurement==='run words'));
});

test('matrix enforces its floors before evaluating rules; removing the hook admits vacuity',async()=>{
 const {readFile}=await import('node:fs/promises'),{default:vm}=await import('node:vm');
 const source=(await readFile(new URL('./rule-checks.mjs',import.meta.url),'utf8')).split('export async function ruleChecks')[1];
 const sample=facts();sample.words=sample.words.filter(word=>!word.step);
 const run=async text=>{
  const client={artifacts:'/fixture',cdp:async()=>({identifier:'fixture'}),loaded:async()=>{},evaluate:async expression=>expression.includes('const closed=')?[{
   palette:'auto',themeControl:'Theme: auto',gutter:15,actualGutter:15,menu:true,noticeMeasured:true,closed:sample,open:sample
  }]:undefined};
  const context={ruleViews:[['/runs/22222222','.run-head']],ruleWidths:[1440],ruleFonts:[],ruleThemes:[],ruleGutters:[],
   ruleFixtures:async()=>true,destinationCount:async()=>undefined,ruleCoverage:rules.ruleCoverage,ruleFailures:()=>[],
   ruleGeometry:()=>{},headerLabel:()=>{},performance:{now:()=>0},step:()=>{},writeFile:async()=>{},check:assert.ok,console:{log(){}}};
  vm.createContext(context);vm.runInContext('async function ruleChecks'+text,context);await context.ruleChecks(client);
 };
 await assert.rejects(run(source),/rule measurement floor.*step words/);
 const withoutHook=source.replace(/check\(!coverage\.length,[^\n]+/,'');
 assert.notEqual(withoutHook,source);await assert.doesNotReject(run(withoutHook));
});
