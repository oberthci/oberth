import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
const source=readFileSync(new URL('../../internal/api/ui/issues.js',import.meta.url),'utf8');
function row(agent) {
 const box={h:(tag,attrs,...children)=>({tag,attrs,children}),vendorGlyph:()=>'',span:ms=>Math.floor(ms/60000)+'m',fullTime:v=>v,time:()=>{throw Error('Last seen must be removed');}};
 vm.createContext(box);vm.runInContext(source,box);box.vendorGlyph=()=>'';
 return box.onlineAgentRow({agent:'lane',host:'node',issues:[1],...agent},Date.parse('2026-01-01T00:02:00Z'));
}
function text(node) {return typeof node==='string'?node:(node?.children||[]).flat(Infinity).map(text).join('');}
test('agent row shows only operation age and connected or gone',()=>{
 for(const state of ['connected','gone']) {
  const r=row({last_action:{operation:'run_wait',at:'2026-01-01T00:00:00Z'},state,run_id:'private-run',run_state:'held',step:'verify'});
  assert.equal(r.children.length,4);
  assert.equal(r.children.map(text).join('|'),['lane@node','#1','run_wait 2m',state].join('|'));
  assert.equal(r.children[0].attrs.title,'lane@node · unverified');
  assert.ok(!JSON.stringify(r).includes('private-run'));
  assert.ok(!JSON.stringify(r).includes('Last seen'));
 }
 assert.equal(text(row({state:'gone'}).children[2]),'');
});
