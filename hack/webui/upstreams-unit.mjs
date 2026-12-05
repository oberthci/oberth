import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';

const source=await readFile(new URL('../../internal/api/ui/upstreams.js',import.meta.url),'utf8');
const box={URLSearchParams,document:{querySelector(){return {};}}};
vm.createContext(box);vm.runInContext(source,box);
const evaluate=program=>JSON.parse(JSON.stringify(vm.runInContext(program,box)));
// Unknown, duplicate and empty selections cannot broaden a filter. Global
// issues stay global; a repository's canonical name carries its upstream.
assert.deepEqual(evaluate(`parseUpstreams('mirror,origin,origin')`),['mirror','origin']);
assert.deepEqual(evaluate(`parseUpstreams('')`),[]);
assert.equal(evaluate(`parseUpstreams('*')`),null);
assert.deepEqual(evaluate(`upstreamSelection=['origin'];['origin/team/api','mirror/tools/cli'].map(visibleRepo)`),[true,false]);
assert.deepEqual(evaluate(`[{repo:'mirror/tools/cli',upstream:'origin'},{repo:'',upstream:'origin'},{repo:'',upstream:''}].map(visibleIssue)`),[false,true,true]);
assert.deepEqual(evaluate(`upstreamSelection=[];[{repo:'origin/team/api'},{upstream:'origin'},{upstream:'global'},{}].map(visibleIssue)`),[false,false,true,true]);
assert.equal(evaluate(`hasViewFilters(new URLSearchParams('upstreams=*'))`),false);
assert.equal(evaluate(`hasViewFilters(new URLSearchParams('upstreams='))`),true);
assert.equal(evaluate(`hasViewFilters(new URLSearchParams('upstreams=*&status=failed'))`),true);
// More than 32 selected upstreams use client filtering instead of exceeding
// the existing API argument bound. Its cursor survives an empty visible page.
box.params=query=>new URLSearchParams(Object.entries(query).filter(([,value])=>value!==undefined&&value!==null&&value!=="")).toString();
const reads=[];box.get=async path=>{reads.push(path);return {runs:[{repo:'hidden/team/api'}],next_cursor:'older'};};
const many=await vm.runInContext(`upstreamNames=Array.from({length:33},(_,index)=>'source'+index);upstreamSelection=upstreamNames;upstreamRuns({limit:50},{aborted:false})`,box);
assert.equal(new URLSearchParams(reads[0].split('?')[1]).has('upstreams'),false);
assert.equal(many.runs.length,0);assert.equal(many.next_cursor,'older');
// Counts and issues use the existing bounded server reads for every selection.
// A cursor-bearing reply must never trigger background history reads.
for (const selection of [null, ['mirror'], [], ['empty','mirror','origin']]) {
 reads.length=0;
 box.get=async path=>{reads.push(path);return {issues:[{id:10000}],next_before:9950,total:10000,counts:{open:10000}};};
 vm.runInContext('upstreamSelection='+JSON.stringify(selection),box);
 const choice={state:'closed',work_status:'active',stale:'true',query:'flaky',before:9950};
 box.choice=choice;
 await vm.runInContext('upstreamIssues(choice,{aborted:false})',box);
 assert.equal(reads.length,1);
 let url=new URL(reads[0],'https://oberth.invalid');
 assert.equal(url.pathname,'/api/issues');
 assert.equal(url.searchParams.get('upstreams'),selection===null?null:selection.join(','));
 for (const [key,value] of Object.entries(choice)) assert.equal(url.searchParams.get(key),String(value));
 assert.equal(url.searchParams.get('limit'),'50');
 reads.length=0;
 box.get=async path=>{reads.push(path);return {queued:7,running:8,passed:9,failed:10,cancelled:11};};
 const counts=await vm.runInContext('upstreamCounts({aborted:false})',box);
 assert.equal(reads.length,1);
 url=new URL(reads[0],'https://oberth.invalid');
 assert.equal(url.pathname,'/api/runs/counts');
 assert.equal(url.searchParams.get('upstreams'),selection===null?'*':selection.join(','));
 assert.equal(counts.passed,9);
}
console.log('Upstream unit assertions passed.');
