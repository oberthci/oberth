import assert from 'node:assert/strict';
import {readFile,readdir} from 'node:fs/promises';
import {test} from 'node:test';
import {changesOf,laneFailed,targetProblem,testFailed,uiRoot} from './removal-controls.mjs';

// Every gate runs this unit without a browser: a removal control whose target
// is gone or ambiguous protects nothing, so its list fails here first. Every
// list exports its controls and runs them only when executed directly.
const here=new URL('.',import.meta.url);
const files=await readdir(here),units=new Set(files.filter(name=>name.endsWith('-unit.mjs')));
const names=files.filter(name=>name.endsWith('-controls.mjs')&&name!=='removal-controls.mjs').sort();
const lists=await Promise.all(names.map(async name=>({name,...await import(new URL(name,here))})));

test('every control list exports named controls with a target or a run-time injection',()=>{
 assert.ok(lists.some(list=>list.name==='design-web-controls.mjs'),'Layout A removal controls were not loaded');
 const problems=[];
 for(const {name,controls} of lists){
  if(!Array.isArray(controls)||!controls.length){problems.push(name+': no exported controls');continue;}
  const seen=new Set();
  for(const control of controls){
   if(!control.name||seen.has(control.name))problems.push(name+': missing or repeated name '+control.name);
   seen.add(control.name);
   const targets=changesOf(control);
   if(Boolean(control.inject)===Boolean(targets.length))problems.push(name+' '+control.name+': needs either source targets or an injection');
   for(const change of targets)if(!change.file||typeof change.to!=='string')problems.push(name+' '+control.name+': incomplete target');
  }
 }
 assert.deepEqual(problems,[]);
});

test('every control names the one lane, unit or Go test that decides it',()=>{
 const problems=[];
 for(const {name,controls} of lists)for(const control of controls){
  const deciders=['only','test','goTest','run'].filter(key=>control[key]);
  if(deciders.length!==1)problems.push(name+' '+control.name+': '+(deciders.join(' and ')||'nothing')+' decides it');
  if(control.test&&!units.has(control.test+'-unit.mjs'))problems.push(name+' '+control.name+': no unit '+control.test);
 }
 assert.deepEqual(problems,[]);
});

test('each control target exists exactly as often as its control says',async()=>{
 const stale=[];
 for(const {name,controls,controlRoot=uiRoot} of lists)for(const control of controls){
  for(const change of changesOf(control)){
   const problem=targetProblem(await readFile(new URL(change.file,controlRoot),'utf8'),change);
   if(problem)stale.push(name+' '+control.name+' '+change.file+' '+problem);
  }
 }
 assert.deepEqual(stale,[],'control target missing or ambiguous');
});

test('a control target counts every occurrence',()=>{
 assert.equal(targetProblem('a b a',{from:'a'}),'ambiguous (2 of 1)');
 assert.equal(targetProblem('a b a',{from:'a',occurrences:2}),'');
 assert.equal(targetProblem('a b',{from:'c'}),'missing (0 of 1)');
});

test('each part of a multi-file control needs its own source text',()=>{
 const changes=[{file:'a',from:'x',to:''},{file:'b',to:''}];
 const targets=changesOf({changes});
 assert.deepEqual(targets.map(change=>targetProblem('x',change)),['','missing source text']);
 assert.deepEqual(changesOf({inject:'dom'}),[]);
 assert.ok(targetProblem('x',{from:'missing',occurrences:0}));
});

test('a control fails only on its own deciding test result',()=>{
 const name='archive keeps the last page';
 const passing=['TAP version 13','# Subtest: '+name,'ok 1 - '+name,'# Subtest: other','not ok 2 - other','# fail 1'].join('\n');
 assert.ok(passing.includes(name),'the old output match passes a control whose deciding test passed');
 assert.equal(testFailed(passing,name),false);
 assert.equal(testFailed(passing.replace('not ok 2 - other','not ok 2 - '+name+' after reload'),name),false);
 assert.equal(testFailed('not ok 1 - another '+name,name),false);
 assert.equal(testFailed(passing.replace('ok 1 - '+name,'not ok 1 - '+name),name),true);
 assert.equal(testFailed('    not ok 1 - '+name,name),true,'subtest results count');
});

test('a browser control fails only on its own lane failure',()=>{
 const failure='header must be one row at 1100';
 const passing='ui-browser: start\nchecked: '+failure+'\nui-browser: FAIL (issue-followup: phone header must stay within 100px)';
 assert.ok(passing.includes(failure),'the old output match passes a control whose own assertion held');
 assert.equal(laneFailed(passing,failure),false);
 assert.equal(laneFailed(passing+'\nui-browser: FAIL (issue-followup: '+failure+')',failure),true);
});
