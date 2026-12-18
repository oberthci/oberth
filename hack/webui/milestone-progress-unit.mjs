import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={number:n=>String(n||0),h:(tag,attrs={},...children)=>({tag,attrs,children,style:{setProperty(k,v){this[k]=v;}},append(n){this.children.push(n);}})};vm.createContext(box);
for(const name of ['issue-views.js','milestones.js'])vm.runInContext(await readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8'),box);
test('milestone progress uses workspace views and tab titles, ignoring authored counts',()=>{
 const counts={open:999,closed:999,released:null,merged:null,working:99,blocked:99,backlog:99,views:{closed:1,merged:5,review:5,working:4,blocked:6,idle:2,backlog:2}};
 const bar=box.milestoneBar(counts);
 assert.deepEqual(bar.children.map(n=>[n.attrs.class,n.style.width]),[['segment-done','4%'],['segment-progress','56%']]);
 assert.equal(bar.attrs['aria-label'],'1 done · 14 in progress · 10 left');
 assert.equal(bar.attrs.title,bar.attrs['aria-label']);
 assert.equal(box.milestoneBreakdown(counts),'1 Closed · 5 Merged · 5 Review · 4 Working · 6 Blocked · 2 Idle · 2 Backlog');
 assert.deepEqual(box.milestoneBar({views:{blocked:3,backlog:1}}).children.length,0,'nothing done or in progress leaves the whole track empty');
 assert.equal(box.milestoneBar({views:{blocked:3,backlog:1}}).attrs['aria-label'],'0 done · 0 in progress · 4 left');
 assert.equal(box.milestoneCount(counts),'1/25');
 assert.equal(box.issueViewCount(counts,'merged'),5);
});
test('empty workspace has no invented progress',()=>{
 assert.equal(box.milestoneBar({}).children.length,0);
 assert.equal(box.milestoneCount({}),'0/0');
});
