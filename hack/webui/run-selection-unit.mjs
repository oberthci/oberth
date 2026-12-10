import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=await readFile(new URL('../../internal/api/ui/run-views.js',import.meta.url),'utf8');
test('server resolved selectors share counts and picker identity, including empty repositories',async()=>{
 const calls=[],box={URLSearchParams,params:values=>new URLSearchParams(values).toString(),get:async path=>{calls.push(path);return {repositories:[{repo:'origin/team/widget'}]};}};vm.createContext(box);vm.runInContext(source,box);
 for(const selector of ['repo=widget','repo=origin/team/widget','repos=widget,origin/team/widget','repo=widget&repos=mirror/team/widget']){
  const selected=await vm.runInContext(`resolveRunRepos(new URLSearchParams(${JSON.stringify(selector)}))`,box);
  assert.deepEqual(Array.from(selected),['origin/team/widget']);
  box.selected=selected;box.counts={repositories:[{repo:'origin/team/widget',counts:{failed:2}},{repo:'mirror/team/widget',counts:{passed:4}}]};
  assert.equal(vm.runInContext('runViewCount(selectedRunCounts(counts,selected),"all")',box),2);
  box.counts={repositories:[]};assert.equal(vm.runInContext('runViewCount(selectedRunCounts(counts,selected),"all")',box),0);
 }
 assert.equal(calls.length,3);assert.ok(calls.every(path=>new URL(path,'http://local').searchParams.get('repo')==='widget'));
 box.get=async()=>{throw Error('ambiguous repository');};
 await assert.rejects(vm.runInContext('resolveRunRepos(new URLSearchParams("repo=widget"))',box),/ambiguous/);
});
