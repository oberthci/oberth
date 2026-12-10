import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const box={number:n=>String(n||0),h:(tag,attrs={},...children)=>({tag,attrs,children,style:{setProperty(k,v){this[k]=v;}},append(n){this.children.push(n);}})};vm.createContext(box);
vm.runInContext(await readFile(new URL('../../internal/api/ui/milestones.js',import.meta.url),'utf8'),box);
test('milestone progress shares disjoint segments and leaves waiting/todo empty',()=>{
 const counts={open:24,closed:1,released:2,landed:3,review:5,active:4,waiting:6,todo:4};
 const bar=box.milestoneBar(counts);
 assert.deepEqual(bar.children.map(n=>[n.attrs.class,n.style.width]),[['segment-closed','4%'],['segment-released','8%'],['segment-landed','12%'],['segment-review','20%'],['segment-active','16%']]);
 assert.equal(bar.attrs['aria-label'],'3 landed · 2 released · 1 closed · 5 review · 4 active · 6 waiting · 4 todo');
 assert.equal(box.milestoneCount(counts),'3/25');
});
test('unknown delivery never fabricates progress; empty milestone has no segments',()=>{
 for(const field of ['landed','released'])assert.equal(box.milestoneBar({[field]:null}).attrs.title,'Delivery evidence unavailable');
 assert.equal(box.milestoneBar({}).children.length,0);
});
