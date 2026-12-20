import assert from 'node:assert/strict';
import {readdir} from 'node:fs/promises';
import {test} from 'node:test';
import {runUnitControls} from './removal-controls.mjs';

// Browser controls take a browser run each; the reviewer of a page change runs those.
test('every removal control that a unit decides fails its test',async()=>{
 const here=new URL('.',import.meta.url);let count=0;
 for(const name of (await readdir(here)).filter(name=>name.endsWith('-controls.mjs')&&name!=='removal-controls.mjs').sort()) {
  const {controls,controlRoot}=await import(new URL(name,here)),units=controls.filter(control=>control.test);
  if(units.length)await runUnitControls(units,controlRoot);
  count+=units.length;
 }
 assert.ok(count>0,'no unit-decided removal controls found');
 assert.ok(!process.exitCode,'a removal control is red');
});
