import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
const h=(tag,attrs={},...children)=>({tag,attrs:attrs||{},children:children.flat(Infinity).filter(n=>n!=null&&n!==false),classList:{add(){}},
 append(...nodes){this.children.push(...nodes);},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}});
const box={h,URLSearchParams,clock:()=>h('span'),time:()=>h('time'),plainReason:text=>text||'',notEvidence:()=>false,
 button:label=>h('button',{},label),action:label=>h('button',{},label),document:{querySelector:()=>({content:{cloneNode:()=>h('svg')}})}};
vm.createContext(box);
for(const name of ['run.js','run-views.js'])vm.runInContext(await source(name),box);

test('run list names the recorded assistance once and keeps the cause',()=>{
 const shown=run=>box.runListMessage({status:'failed',...run});
 assert.equal(shown({assist_count:1,assist_detail:'patched, resume failed',display_reason:'exit 1'}),'patched, resume failed · exit 1');
 assert.equal(shown({assist_count:2,display_reason:'assisted; not evidence'}),'assisted ×2 · not evidence');
 assert.equal(shown({status:'passed',display_reason:'passed before patch'}),'not evidence');
 assert.equal(shown({display_reason:'image pull failed'}),'image pull failed');
});
test('step header and assist mark show the recorded outcome',()=>{
 const step={name:'unit',plan_path:'unit',status:'passed',assist_state:'resumed, passed',assist_detail:'patched and resumed, passed'};
 assert.equal(box.stepAssistMark(step).attrs.title,'patched and resumed, passed');
 assert.match(h('div',{},box.stepHeader(step,{})).textContent,/patched and resumed, passed/);
});
test('a running header counts the steps that have failed so far',()=>{
 const run={id:'12345678',status:'running',passed:3,failed:2,step_count:9,steps_planned_exact:true};
 assert.match(box.runFacts(run).textContent,/3\/9 steps passed, 2 failed/);
 assert.doesNotMatch(box.runFacts({...run,failed:0}).textContent,/failed/);
});
