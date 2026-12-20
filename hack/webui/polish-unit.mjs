import {uiSource} from '../test-support/ui-source.mjs';
import {resolve} from 'node:path';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=name=>uiSource(name,{directory:process.env.POLISH_UI_DIR});
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(n=>n!=null),style:{setProperty(k,v){this[k]=v;}},append(n){this.children.push(n);},get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:n).join('');},set textContent(value){this.children=[value];}});
const box={h,Date,performance,screen:null,fullTime:at=>new Date(at).toString(),time:(at,attrs,now)=>h('time',{...attrs,datetime:at,title:new Date(at).toString()},'2h ago')};vm.createContext(box);
box.params=values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString();
const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function time('),app.indexOf('function refName(')),box);
vm.runInContext(app.slice(app.indexOf('function pagePosition('),app.indexOf('function placePopover(')),box);
vm.runInContext(app.slice(app.indexOf('function state('),app.indexOf('setInterval(')),box);
box.assistMark=()=>h('span');
for(const name of ['issues.js','milestones.js','status-glossary.js','issue-views.js'])vm.runInContext(await source(name),box);
// Selected scopes share the server page, counts and cursor order.
vm.runInContext(await source('issue-data.js'),box);
test('a compact age stays compact on the display clock',()=>{
 const at=new Date(Date.now()-7500000).toISOString(),node={dateTime:at,dataset:{compact:'true'}};
 box.document={querySelectorAll:selector=>selector==='time[datetime]'?[node]:[]};box.fitStepClocks=()=>{};box.refreshExpired=()=>{};box.armPageClock=()=>{};
 vm.runInContext('refreshTimes()',box);
 assert.equal(node.textContent,'2h ago');
 delete node.dataset.compact;vm.runInContext('refreshTimes()',box);
 assert.equal(node.textContent,'2h 5m ago');
});
test('page positions use plain digits',()=>{
 assert.equal(vm.runInContext('pagePosition({offset:1200,total:12345},50)',box),'1201-1250 of 12345');
});
test('assisted help says its pass is not evidence',()=>{
 assert.match(vm.runInContext('statusGlossary.assisted',box),/pass.*does not count as evidence/);
});
