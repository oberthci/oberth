import {readFile,readdir} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const stale = text => [...text.matchAll(/(["'`])\/(issues|repos|runs)\?(?!q=)(?:[a-z_]+=)?/g)].map(hit=>hit[0]);

test('G11 shipped browser links use only q for list state',async()=>{
 const root=new URL('../../internal/api/ui/',import.meta.url);
 for(const path of await readdir(root))if(/\.(?:js|html)$/.test(path)){
  assert.deepEqual(stale(await readFile(new URL(path,root),'utf8')),[],path);
 }
});
test('G11 identifies old browser links and leaves API paths and details intact',()=>{
 assert.deepEqual(stale('"/runs?repo=api"'),['"/runs?repo=']);
 assert.deepEqual(stale('"\/runs?q=repo%3Aapi" "/api/repos?repo=api" "/issues/42?tab=activity"'),[]);
});
