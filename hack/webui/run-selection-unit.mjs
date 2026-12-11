import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=await readFile(new URL('../../internal/api/ui/run-views.js',import.meta.url),'utf8');
test('server resolved selectors share counts and picker identity, including empty repositories',async()=>{
 const calls=[],box={URLSearchParams,params:values=>new URLSearchParams(values).toString(),get:async path=>{calls.push(path);return {repositories:[{repo:'origin/team/widget'}]};}};vm.createContext(box);vm.runInContext(source,box);
 for(const selector of ['repos=widget','repos=origin/team/widget','repos=widget,origin/team/widget']){
  const selected=await vm.runInContext(`resolveRunRepos(new URLSearchParams(${JSON.stringify(selector)}))`,box);
  assert.deepEqual(Array.from(selected),['origin/team/widget']);
  box.selected=selected;box.counts={repositories:[{repo:'origin/team/widget',counts:{failed:2}},{repo:'mirror/team/widget',counts:{passed:4}}]};
  assert.equal(vm.runInContext('runViewCount(selectedRunCounts(counts,selected),"all")',box),2);
  box.counts={repositories:[]};assert.equal(vm.runInContext('runViewCount(selectedRunCounts(counts,selected),"all")',box),0);
 }
 assert.equal(calls.length,2);assert.ok(calls.every(path=>new URL(path,'http://local').searchParams.get('repo')==='widget'));
 box.get=async()=>{throw Error('ambiguous repository');};
 await assert.rejects(vm.runInContext('resolveRunRepos(new URLSearchParams("repos=widget"))',box),/ambiguous/);
});

test('Runs reads only canonical repos and never translates repo',()=>{
 const box={URLSearchParams};vm.createContext(box);vm.runInContext(source,box);
 for(const query of ['repo=widget','repo=widget&repos=mirror/team/widget']) {
  const got=vm.runInContext(`selectedRunRepos(new URLSearchParams(${JSON.stringify(query)}))`,box);
  assert.deepEqual(Array.from(got),query.includes('&')?['mirror/team/widget']:[]);
 }
});
test('all Runs links use repos, including title, repo rows, issues and jump',async()=>{
 for(const file of ['run.js','lists.js','issues.js','jump.js']) {
  const text=await readFile(new URL('../../internal/api/ui/'+file,import.meta.url),'utf8');
  const links=[...text.matchAll(/"\/runs\?" \+ params\(\{([^}]+)\}/g)].map(m=>m[1]);
  assert.ok(links.length,file+' has no checked Runs links');
  assert.ok(links.every(link=>!/\brepo:/.test(link)&&/\brepos:/.test(link)),file+' emits an old repo link');
 }
});

test('upstream changes retain only visible canonical run repositories and preserve issue scope',async()=>{
 const upstream=await readFile(new URL('../../internal/api/ui/upstreams.js',import.meta.url),'utf8');
 const box={URL,URLSearchParams,upstreamSelection:null,route(){},location:{href:'http://local/runs?repos=origin/team/widget,mirror/team/widget&ref=topic&before=old&after=new'},history:{pushState(a,b,url){box.destination=url;}}};
 box.visibleRepo=repo=>box.upstreamSelection.includes(repo.split('/')[0]);vm.createContext(box);vm.runInContext(source,box);
 vm.runInContext(upstream.slice(upstream.indexOf('function chooseUpstreams('),upstream.indexOf('function closeUpstreams(')),box);
 box.chooseUpstreams(['origin']);let query=new URL(box.destination,'http://local').searchParams;
 assert.equal(query.get('repos'),'origin/team/widget');assert.equal(query.get('ref'),'topic');assert.equal(query.has('before'),false);assert.equal(query.has('after'),false);assert.equal(query.has('repo'),false);
 box.location.href='http://local/issues?repo=origin/team/widget&view=review';box.chooseUpstreams(['mirror']);query=new URL(box.destination,'http://local').searchParams;
 assert.equal(query.has('repo'),false);assert.equal(query.get('view'),'review');
});
