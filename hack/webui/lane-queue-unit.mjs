import {runLaneQueue} from './lane-queue.mjs';
import assert from 'node:assert/strict';
import {test} from 'node:test';

test('the queue joins failures and continues every later lane with one or two workers',async()=>{
 for(const workers of [1,2]){
  const calls=[],jobs=['alpha','beta','gamma','delta'];let active=0,maximum=0;
  const results=await runLaneQueue(jobs,workers,async name=>{
   calls.push(name);active++;maximum=Math.max(maximum,active);await Promise.resolve();active--;
   if(['alpha','gamma'].includes(name))throw Error(name);return name;
  });
  assert.deepEqual(calls,jobs);assert.equal(maximum,workers);
  assert.deepEqual(results.map(r=>r.status),['rejected','fulfilled','rejected','fulfilled']);
  assert.equal(results[1].value,'beta');assert.equal(results[2].reason.message,'gamma');
 }
 assert.deepEqual(await runLaneQueue([],2,()=>assert.fail()),[]);
});
