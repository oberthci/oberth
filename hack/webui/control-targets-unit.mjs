import assert from 'node:assert/strict';
import {readFile,readdir} from 'node:fs/promises';
import {test} from 'node:test';

// Every gate runs this unit without a browser: a removal control whose target
// is gone or ambiguous protects nothing, so its list fails here first.
const here=new URL('.',import.meta.url),ui=new URL('../../internal/api/ui/',import.meta.url);
const lists=[];
for(const name of (await readdir(here)).filter(name=>name.endsWith('-controls.mjs')).sort())
 if((await readFile(new URL(name,here),'utf8')).includes('\nexport const controls=['))lists.push(name);

test('the design-pass control lists export their controls',()=>{
 for(const name of ['design-pass-controls.mjs','issue-r2-controls.mjs','repo-pick-controls.mjs','shared-tabs-controls.mjs','theme-controls.mjs'])assert.ok(lists.includes(name),name);
});

test('each exported control target exists exactly once',async()=>{
 const stale=[];
 for(const name of lists){
  const {controls}=await import(new URL(name,here));
  assert.ok(controls.length>0,name);
  for(const control of controls)for(const change of control.changes||[control]){
   const text=await readFile(new URL(change.file,ui),'utf8');
   if(text.split(change.from).length!==2)stale.push(name+' '+control.name+' '+change.file);
  }
 }
 assert.deepEqual(stale,[],'control target missing or ambiguous');
});
