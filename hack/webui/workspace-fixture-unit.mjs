import * as fixture from './workspace-fixture.mjs';
import {issueTitleFixture} from './issue-title-fixture.mjs';
import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';

const views=rows=>rows.reduce((counts,issue)=>{const view=fixture.fixtureIssueView(issue);counts[view]=(counts[view]||0)+1;return counts;},{});
test('workspace and title fixtures derive disjoint view counts from their evidence',()=>{
 for(const data of [fixture.workspaceFixture(),fixture.workspaceFixture(true),issueTitleFixture(fixture.workspaceFixture)]){
  assert.deepEqual(data.counts.views,views(data.issues));
  assert.equal(data.counts.open+data.counts.closed,data.issues.length);
  for(const key of ['working','review','blocked','idle','backlog','merged','closed'])assert.equal(data.counts[key],data.counts.views[key]||0,key);
  for(const issue of [...data.issues,...data.milestones]){
   assert.ok(['','review','waiting'].includes(issue.work_status));
   assert.ok(!Object.hasOwn(issue,'stale'));
   assert.ok(!issue.delivery||['none','merged','released'].includes(issue.delivery));
  }
  assert.ok(data.milestones.every(m=>Object.hasOwn(m,'counts')),'every milestone carries progress, including closed ones');
  for(const counts of [data.counts,data.unassigned,...data.milestones.map(m=>m.counts)]){
   for(const key of ['todo','active','stale','stale_active','landed','waiting'])assert.ok(!Object.hasOwn(counts,key),key);
   assert.ok(Object.values(counts).filter(v=>typeof v==='number').every(Number.isFinite));
  }
 }
});
test('fixture counts retain every view, released subset and distinct live claimant',()=>{
 const lock={owner:'worker',expires_at:'2026-11-16T21:00:00Z'},ended={...lock,ended_at:'2026-11-16T20:00:00Z'};
 const rows=[{state:'closed',lock},{delivery:'released',lock},{delivery:'merged'}, {work_status:'review'}, {work_status:'waiting'}, {lock},{lock},{last_worker:ended},{}];
 const counts=fixture.fixtureIssueCounts(rows);
 assert.deepEqual(counts.views,{closed:1,merged:2,review:1,blocked:1,working:2,idle:1,backlog:1});
 assert.equal(counts.open,8);assert.equal(counts.closed,1);assert.equal(counts.released,1);assert.equal(counts.agents,1);
});
test('fixture API recomputes page, parent, detail and unassigned counts after evidence changes',async()=>{
 const data=fixture.workspaceFixture(),context={URL,Response,location:{href:'http://fixture.invalid'},window:{},fetch:()=>assert.fail('unexpected native fetch')};
 vm.createContext(context);vm.runInContext(fixture.workspaceInjection(data),context);
 vm.runInContext("workspaceData.issues[0].lock=null;workspaceData.issues[0].work_status='waiting';",context);
 const read=async path=>(await context.window.fetch(path)).json();
 const page=await read('/api/issues?state=all&limit=2');
 assert.deepEqual(page.counts.views,views(data.issues.map((issue,index)=>index?issue:{...issue,lock:null,work_status:'waiting'})));
 assert.equal(page.issues.length,2);assert.equal(page.total,data.issues.length);
 const detail=await read('/api/issues/'+data.issues[0].id),parent=page.workspace.milestones.find(m=>m.id===data.issues[0].milestone);
 assert.deepEqual(detail.milestone_summary.counts,parent.counts);
 assert.equal(parent.counts.blocked,1);
 const selected=await read('/api/issues?milestone='+parent.id+'&state=all&limit=50');
 assert.deepEqual(selected.counts.views,parent.counts.views);
 const unassigned=await read('/api/issues?unassigned=true&state=all');
 assert.deepEqual(unassigned.counts,page.workspace.unassigned);
});
test('workspace and row priority totals follow the same selected priorities',async()=>{
 const data=fixture.workspaceFixture(),base=data.issues[0];
 data.issues=['high','medium','low'].map((priority,i)=>({...base,id:301-i,title:'Example task',priority,state:'open'}));
 data.issues.push({...base,id:298,title:'Other task',priority:'low'}, {...base,id:297,title:'Example task',priority:'low',state:'closed'});
 const context={URL,Response,location:{href:'http://fixture.invalid'},window:{},fetch:()=>assert.fail('unexpected native fetch')};
 vm.createContext(context);vm.runInContext(fixture.workspaceInjection(data),context);
 const read=async q=>(await context.window.fetch('/api/issues?query=Example&'+q)).json();
 for(const [priority,total] of [['high,medium',2],['low',1],['high,medium,low',3]]){
  const page=await read('workspace=true&priority='+priority);
  assert.deepEqual(['high','medium','low'].map(key=>page.counts[key]||0),['high','medium','low'].map(key=>priority.split(',').includes(key)?1:0));
  assert.deepEqual(page.workspace.counts.views,fixture.fixtureIssueCounts(data.issues.filter(i=>i.title==='Example task'&&priority.split(',').includes(i.priority))).views);
  assert.equal(page.total,total);assert.equal(page.counts.open,total);assert.equal(page.issues.length,total);
 }
 const rows=await read('priority=high,medium');
 assert.equal(rows.counts.low||0,0,'row-only reads keep their priority filter');
});
