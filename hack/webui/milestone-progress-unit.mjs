import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={number:n=>String(n||0),h:(tag,attrs={},...children)=>({tag,attrs,children,style:{setProperty(k,v){this[k]=v;}},append(n){this.children.push(n);}})};vm.createContext(box);
for(const name of ['issue-views.js','milestones.js'])vm.runInContext(await readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8'),box);
test('milestone progress uses workspace views and tab titles, ignoring authored counts',()=>{
 const counts={open:999,closed:999,released:null,merged:null,working:99,blocked:99,backlog:99,views:{closed:1,merged:5,review:5,working:4,blocked:6,idle:2,backlog:2}};
 const bar=box.milestoneBar(counts);
 assert.deepEqual(bar.children.map(n=>[n.attrs.class,n.style.width]),[['segment-closed','4%'],['segment-merged','20%'],['segment-review','20%'],['segment-working','16%'],['segment-blocked','24%'],['segment-idle','8%'],['segment-backlog','8%']]);
 assert.equal(bar.attrs['aria-label'],'1 Closed · 5 Merged · 5 Review · 4 Working · 6 Blocked · 2 Idle · 2 Backlog');
 assert.equal(box.milestoneCount(counts),'6/25');
 assert.equal(box.issueViewCount(counts,'merged'),5);
});
test('empty workspace has no invented progress',()=>{
 assert.equal(box.milestoneBar({}).children.length,0);
 assert.equal(box.milestoneCount({}),'0/0');
});
