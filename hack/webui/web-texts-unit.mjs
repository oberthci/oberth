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
test('Status upstream and fix-resume counters agree for zero, one, several and thousands',async()=>{
 for(const count of [0,1,2,1234]){
  const box=await context(),suffix=count===1?'':'s',totals={window_run_count:count,run_count:count,resumes:count,resumed_passed_runs:count,steps_continued:count,patches_captured:0};
  box.get=async path=>path.startsWith('/api/status')?{version:'1'}:path.startsWith('/api/repos')?{repositories:[{}],upstreams:Array(count).fill({})}:{};
  box.runsToday=async()=>({total:count,failed:count});box.call=async()=>({totals});box.holdStatsRows=()=>[];
  box.pageFact=(name,value)=>h('div',{},name,h('span',{},value));box.pageSide=()=>null;
  const view={controller:{signal:{aborted:false}}};box.statusScreen(view);await view.read();
  assert.equal(nodes(box.main).find(n=>n.children[0]==='Repositories').children[1].textContent,'1, '+count+' upstream'+suffix);
  assert.ok(box.main.textContent.includes(`${count} run${suffix}, ${count} resume${suffix}, ${count} passed after resume, ${count} step${suffix} continued`),box.main.textContent);
  const statsBox=await context(),rows=nodes(h('div',{},statsBox.holdStatsRows({totals,repositories:[{...totals,repo:'origin/team/sample'}]}))).filter(n=>n.attrs.class?.split(' ').includes('setting-row'));
  for(const name of ['Totals','origin/team/sample'])assert.equal(rows.find(n=>n.children[0].textContent===name).children[1].textContent,count+' run'+suffix);
 }
});
test('activity call counts agree for zero, one, several, thousands and absent counts',async()=>{
 const box=await context();
 for(const count of [0,1,2,1234,null]){
  const section=box.issueActivity({id:42,activityRows:[{kind:'tool',what:'Inspect',at:'2026-12-01',calls:count}]},new URLSearchParams());
  assert.equal(nodes(section).find(n=>n.attrs.class==='activity-name').textContent,'Inspect'+(count===null?'':` · ${count} call${count===1?'':'s'}`));
 }
});
test('repository key marks explain SSH key source and preserve refusal homes',async()=>{
 const box=await context();
 for(const source of ['upstream','repository']){
  const row=box.repoRow({repo:'origin/team/sample',ssh_identity:{source,fingerprint:'SHA256:public'}}),mark=row.children[0].children[1],legend='SSH key: '+source;
  assert.equal(mark.attrs.title,legend);assert.equal(mark.attrs['aria-label'],legend);
  assert.equal(mark.children[0].attrs.title,legend);assert.equal(mark.textContent,source==='upstream'?'U':'R');
  assert.ok(!JSON.stringify(row).includes('SHA256:public'));assert.equal(row.children.length,6);
 }
 const identity={display_reason:'SSH identity refused.',remedy:'Ask an administrator.'};
 const row=box.repoRow({repo:'origin/team/sample',ssh_identity:identity},identity.display_reason);
 assert.equal(row.children[0].children.length,1);assert.equal(row.children[5].textContent,identity.display_reason);assert.equal(row.children[5].attrs.title,identity.display_reason+' '+identity.remedy);
 assert.equal(box.repoRow({repo:'origin/team/sample'}).children[0].children.length,1);
});
