import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(n=>n!=null),append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes.flat(Infinity).filter(n=>n!=null);},setAttribute(key,value){this.attrs[key]=value;},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}});
const nodes=n=>typeof n==='object'?[n,...n.children.flatMap(nodes)]:[];
async function context(){
 const box={h,window:{},URLSearchParams,number:String,time:String,fullTime:String,params:()=>'',refName:String,state:()=>h('span'),notEvidence:()=>false,main:h('main'),location:{search:''},refresh(){},detail:()=>null,workspaceAgents:x=>x,milestoneAgents:()=>null};
 vm.createContext(box);const app=await uiSource('app.js');vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);
 for(const file of ['issue-data.js','issues.js','lists.js','status.js'])vm.runInContext(await uiSource(file),box);
 return box;
}
test('Status fix-resume counters agree for one and several',async()=>{
 const box=await context(),shown=count=>h('main',{},box.holdStatsRows({totals:{window_run_count:count},repositories:[{repo:'origin/team/api',window_run_count:count}]})).textContent;
 assert.equal((shown(1).match(/1 run(?!s)/g)||[]).length,2);assert.equal((shown(2).match(/2 runs/g)||[]).length,2);
});
test('activity call counts agree for zero, one, several, thousands and absent counts',async()=>{
 const box=await context();
 for(const count of [0,1,2,1234,null]){
  const section=box.issueActivity({id:42,activityRows:[{kind:'tool',what:'Inspect',at:'2026-12-01',calls:count}]},new URLSearchParams());
  assert.equal(nodes(section).find(n=>n.attrs.class==='activity-name').textContent,'Inspect'+(count===null?'':` · ${count} call${count===1?'':'s'}`));
 }
});
