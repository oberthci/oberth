import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=await readFile(new URL('../../internal/api/ui/run.js',import.meta.url),'utf8');
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(n=>n!=null),classList:{add(){}},append(...nodes){this.children.push(...nodes);},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}});
const nodes=n=>typeof n==='object'?[n,...n.children.flatMap(nodes)]:[];
test('hold reason keeps server words for nobody, told, working, ended session and ended hold',()=>{
 const box={h,stepSelector:step=>step.plan_path,plainReason:String,clock:()=>'',notEvidence:()=>false,button:label=>h('button',{},label),action:label=>h('button',{},label)};
 vm.createContext(box);vm.runInContext(source,box);
 for(const reason of ['held; no agent waiting; ends 12:20 UTC','held; agent waiting; ends 12:20 UTC','told lane@box 1 min ago','lane@box is on it, last action 1 min ago','lane@box session ended 12:01','']) {
  const step={plan_path:'build',name:'Build',status:reason?'held':'passed',hold_reason:reason};
  box.step=step;box.view={run:{id:'12345678',held:!!reason,steps:[step]},holds:reason?[{step:'build',actionable:true,hold_reason:reason}]:[]};
  const root=h('main',{},vm.runInContext('stepHeader(step,view)',box)),lines=nodes(root).filter(n=>n.attrs.class==='hold-participation');
  assert.equal(lines.length,reason?1:0);if(reason)assert.equal(lines[0].textContent,reason);
  assert.ok(!root.textContent.includes('\n'));
 }
});
