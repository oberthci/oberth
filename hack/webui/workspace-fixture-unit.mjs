import * as fixture from './workspace-fixture.mjs';
import {issueTitleFixture} from './issue-title-fixture.mjs';
import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';

function injected(data) {
 const context = {URL,Response,location:{href:'http://fixture.invalid'},window:{},fetch:()=>assert.fail('unexpected native fetch')};
 vm.createContext(context);
 vm.runInContext(fixture.workspaceInjection(data),context);
 return context;
}
test('workspace and title fixtures derive disjoint view counts from their evidence',()=>{
 for (const data of [fixture.workspaceFixture(),fixture.workspaceFixture(true),issueTitleFixture(fixture.workspaceFixture)]) {
  const keys=['in-progress','idle','todo','backlog','closed'];
  for (const key of keys) assert.equal(data.counts.views[key],data.issues.filter(row=>fixture.fixtureIssueView(row)===key).length);
  assert.equal(keys.reduce((all,key)=>all+data.counts.views[key],0),data.issues.length);
  assert.equal(data.counts.views.open+data.counts.views.backlog+data.counts.views.closed,data.issues.length);
  assert.ok(data.milestones.every(m=>Object.hasOwn(m,'counts')));
 }
});
test('fixture counts keep the open rollup and backlog distinct',()=>{
 const lock={owner:'worker',expires_at:'2026-11-16T21:00:00Z'},ended={...lock,ended_at:'2026-11-16T20:00:00Z'};
 const rows=[{state:'closed',lock},{delivery:'released',lock},{priority:'backlog',lock},{priority:'backlog'},{last_worker:ended},{}];
 const counts=fixture.fixtureIssueCounts(rows);
 assert.deepEqual(counts.views,{open:4,closed:1,'in-progress':2,idle:1,todo:1,backlog:1});
});
test('fixture API recomputes page, parent, detail and unassigned counts after evidence changes',async()=>{
 const data=fixture.workspaceFixture(),context=injected(data);
 vm.runInContext("workspaceData.issues[0].lock=null;workspaceData.issues[0].priority='backlog';",context);
 const read=async path=>(await context.window.fetch(path)).json();
 const page=await read('/api/issues?view=open&workspace=true&limit=2');
 const views=fixture.fixtureIssueCounts(data.issues.map((row,index)=>index?row:{...row,lock:null,priority:'backlog'})).views;
 assert.deepEqual(page.counts.views,views);
 assert.equal(page.issues.length,2);
 assert.equal(page.total,views.open);
 const detail=await read('/api/issues/'+data.issues[0].id),parent=page.milestones.find(m=>m.id===data.issues[0].milestone);
 assert.equal(detail.milestone_summary.counts.views.backlog,1);
 assert.equal(parent.total,3);
 assert.equal(parent.count,1);
 const selected=await read('/api/issues?view=open&milestones='+parent.id+'&limit=50');
 assert.equal(selected.total,parent.count);
 const unassigned=await read('/api/issues?view=open&unassigned=true');
 assert.equal(unassigned.total,page.unassigned_count);
});
test('workspace priority candidates retain other filters; row totals retain priority',async()=>{
 const data=fixture.workspaceFixture(),base=data.issues[0];
 data.issues=['high','medium','low'].map((priority,i)=>({...base,id:301-i,title:'Example task',priority,state:'open'}));
 data.issues.push({...base,id:298,title:'Other task',priority:'low'}, {...base,id:297,title:'Example task',priority:'low',state:'closed'});
 const context=injected(data);
 const read=async q=>(await context.window.fetch('/api/issues?view=open&query=Example&'+q)).json();
 for (const [priority,total] of [['high,medium',2],['low',1],['high,medium,low',3]]) {
  const page=await read('workspace=true&priority='+priority);
  assert.deepEqual(page.counts.priorities,{high:1,medium:1,low:1});
  assert.equal(page.total,total);
  assert.equal(page.counts.views.open,total);
  assert.equal(page.issues.length,total);
 }
 const rows=await read('priority=high,medium');
 assert.equal(rows.counts.views.open,2);
});
