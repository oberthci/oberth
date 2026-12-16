import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(n=>n!=null),append(...nodes){this.children.push(...nodes);}});
const text=n=>typeof n==='object'?n.children.map(text).join(''):String(n);
const box={h,action:label=>h('button',{},label),refName:ref=>ref.replace(/^refs\/heads\//,''),copy:{cancel:['Cancel?']}};
vm.createContext(box);vm.runInContext(await uiSource('run.js'),box);
const base={id:'invented',repo:'origin/team/sample',ref:'refs/heads/topic',commit_sha:'a'.repeat(40),next:{name:'promote',arguments:{repo:'origin/team/sample',sha:'a'.repeat(40)}},status:'passed'};
const repositories=[{repo:base.repo,default_branch:'main'}];
function buttons(run,repos=repositories){return box.runActions({controller:new AbortController()},run,repos).children.map(text);}
test('passed repair cannot offer Promote and explains the required unassisted pass',()=>{
 for(const assistance_exclusion of [undefined,{},...['held','hold expired','pod replaced','hold state unknown','resumed'].map(reason=>({reason,step:'build'}))])for(const assist_count of [0,1,3]){
  const run={...base,assistance_exclusion,assist_count};
  if(!assistance_exclusion?.reason&&!assist_count)continue;
  assert.deepEqual(buttons(run),['Rerun']);
  const notice=box.runNotice(run);assert.equal(text(notice),'Cannot promote: needs an unassisted pass');
  assert.ok(text(notice).length<=40);
 }
});
test('ordinary passed run and all existing action scopes remain unchanged',()=>{
 for(const extra of [{},{assist_requested:true,assist_count:0},{assistance_exclusion:{},assist_count:0}]){
  const run={...base,...extra};assert.deepEqual(buttons(run),['Rerun','Promote']);assert.equal(box.runNotice(run),null);
 }
 for(const run of [{...base,commit_sha:''},{...base,ref:'refs/heads/main'}])assert.deepEqual(buttons(run),['Rerun']);
 assert.deepEqual(buttons(base,[]),['Rerun']);
 for(const [status,want] of [['queued',['Cancel']],['running',['Cancel']],['failed',['Rerun']],['cancelled',['Rerun']]]){
  assert.deepEqual(buttons({...base,status,assist_count:2}),want);
 }
});

test('empty issue headings reserve readable repository, status and agent columns',async()=>{
 const css=await uiSource('issues.css');
 const rules=[...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)];
 const minimum=column=>rules.filter(([,selector])=>selector.includes('.issues:has(> .empty)')&&selector.trim().endsWith('> .'+column)).flatMap(([, ,body])=>[...body.matchAll(/min-inline-size:\s*([\d.]+)(ch|px)/g)]).map(([,value,unit])=>Number(value)*(unit==='ch'?6.6:1));
 for(const [column,pixels] of [['place',100],['state-heading',84],['agent',150]]){
  assert.ok(minimum(column).some(width=>width>=pixels),column+' must reserve readable column space without issue rows');
 }
 assert.ok(!rules.some(([,selector])=>selector.includes('.issues:has(> .empty)')&&!selector.includes('.head')),'empty-only sizing must stay on headings');
});
