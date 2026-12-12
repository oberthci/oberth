import assert from 'node:assert/strict';
import {test} from 'node:test';
import {destinationCount} from './rule-counts.mjs';

function reader(pages) {
 let path='/runs?view=all&repos=origin/team/api',calls=[];
 return {calls,loaded:async next=>{calls.push(next);path=next;},evaluate:async source=>source==='screen.reading'?null:pages[path]};
}
const start='/runs?view=all&repos=origin/team/api',next=start+'&before=2';
test('G6 counts the complete linked destination and restores its filtered first page',async()=>{
 const client=reader({[start]:{count:3,keys:['1','2'],next},[next]:{count:3,keys:['3']}});
 assert.equal(await destinationCount(client,start,'.runs'),3);assert.deepEqual(client.calls,[next,start]);
});
test('G6 duplicate pages, rows and changing counts fail instead of hiding a mismatch',async()=>{
 for(const page of [{count:3,keys:['2']},{count:4,keys:['3']},{count:3,keys:['3'],next}]){
  const client=reader({[start]:{count:3,keys:['1','2'],next},[next]:page});
  await assert.rejects(destinationCount(client,start,'.runs'),/G6/);assert.equal(client.calls.at(-1),start);
 }
});
test('G6 issue-linked run lists retain their own scope',async()=>{
 const client={evaluate:()=>{throw Error('issue tab is not a top-level count link');}};
 assert.equal(await destinationCount(client,'/issues/42?tab=activity','.issue'),undefined);
});
