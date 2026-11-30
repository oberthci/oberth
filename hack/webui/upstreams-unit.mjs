import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';

const source=await readFile(new URL('../../internal/api/ui/upstreams.js',import.meta.url),'utf8');
const box={document:{querySelector(){return {};}}};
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
// Page after filtering, with totals across both open and closed issues. The
// second page links both ways and carries exactly the selected metadata.
const page=evaluate(`(()=>{
 const issues=Array.from({length:145},(_,index)=>({id:index+1,state:index%7===0?'closed':'open',work_status:'todo',stale:index%3===0}));
 return [pageUpstreamIssues(issues,{}),pageUpstreamIssues(issues,{before:87}),pageUpstreamIssues(issues,{after:28}),pageUpstreamIssues(issues,{state:'closed'}),pageUpstreamIssues(issues,{stale:'true'}),pageUpstreamIssues([],{})];
})()`);
const ids=Array.from({length:145},(_,index)=>index+1).filter(id=>(id-1)%7!==0).reverse();
assert.deepEqual(page[0].issues.map(issue=>issue.id),ids.slice(0,50));
assert.equal(page[0].total,124);assert.equal(page[0].counts.closed,21);assert.equal(page[0].counts.todo,124);
assert.equal(page[0].counts.stale,42);
assert.deepEqual(page[1].issues.map(issue=>issue.id),ids.filter(id=>id<87).slice(0,50));
assert.equal(page[1].offset,ids.filter(id=>id>=87).length);
assert.equal(page[1].next_after,page[1].issues[0].id);assert.equal(page[1].next_before,page[1].issues.at(-1).id);
assert.deepEqual(page[2].issues.map(issue=>issue.id),ids.filter(id=>id>28).slice(-50));
assert.equal(page[3].total,21);assert.equal(page[4].total,42);
assert.deepEqual(page[5],{issues:[],counts:{open:0,closed:0,todo:0,active:0,waiting:0,review:0,stale:0},total:0,offset:0,next_after:null,next_before:null});
assert.equal(evaluate(`pageUpstreamIssues([{id:1,state:'open',work_status:'todo',stale:false}],{stale:'false'}).total`),1);
// More than 32 selected upstreams use client filtering instead of exceeding
// the existing API argument bound. Its cursor survives an empty visible page.
box.params=query=>new URLSearchParams(Object.entries(query).filter(([,value])=>value!==undefined)).toString();
const reads=[];box.get=async path=>{reads.push(path);return {runs:[{repo:'hidden/team/api'}],next_cursor:'older'};};
const many=await vm.runInContext(`upstreamNames=Array.from({length:33},(_,index)=>'source'+index);upstreamSelection=upstreamNames;upstreamRuns({limit:50},{aborted:false})`,box);
assert.equal(new URLSearchParams(reads[0].split('?')[1]).has('upstreams'),false);
assert.equal(many.runs.length,0);assert.equal(many.next_cursor,'older');
let countReads=0;box.get=async()=>++countReads===1?{runs:[{repo:'mirror/team/api',status:'queued'}],next_cursor:'older'}:{runs:[{repo:'mirror/team/api',status:'passed'}]};
const counts=await vm.runInContext(`upstreamNames=['mirror'];upstreamSelection=['mirror'];upstreamCounts({aborted:false})`,box);
assert.equal(countReads,2);assert.deepEqual(JSON.parse(JSON.stringify(counts)),{queued:1,running:0,passed:1,failed:0,cancelled:0});
console.log('Upstream unit assertions passed.');
