import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
const issues=await uiSource('issues.js');
// Exercise the real read function with a queued frame, rather than a wall-clock budget.
function setup(count) {
 const frames=[],commits=[],signal={aborted:false},fixture=Array.from({length:count},(_,i)=>({agent:'worker-'+i}));
 const list={replaceChildren(...nodes){commits.push(nodes);}},tabs={replaceChildren(){}};let div=0;
 const context=vm.createContext({main:{append(){}},h:(tag,attrs,...children)=>tag==='div'&&++div===1?tabs:tag==='div'&&div===2?list:{tag,attrs,children,style:{}},readIssuePage:async()=>({agents:{rows:fixture}}),issueViewTabs:()=>({}),onlineAgentRow:a=>a,requestAnimationFrame:fn=>frames.push(fn),Date});
 vm.runInContext(issues.slice(issues.indexOf('function agentsScreen(')),context);
 context.view={controller:{signal}};vm.runInContext('agentsScreen(view)',context);
 return {frames,commits,signal,read:()=>context.view.read(),fixture};
}
test('large agent reads yield while keeping the previous list, then commit every identity once',async()=>{
 const v=setup(151),pending=v.read();await new Promise(setImmediate);
 assert.equal(v.commits.length,0,'old list remains during detached construction');
 assert.equal(v.frames.length,1,'yield after at most 50 rows');
 let yields=0;while(v.frames.length){v.frames.shift()();yields++;await new Promise(setImmediate);}
 await pending;assert.equal(yields,3);assert.equal(v.commits.length,1);
 const batches=v.commits[0].slice(1);
 assert.deepEqual(batches.map(b=>b.children.flat()).flat(),v.fixture);
 assert.deepEqual(batches.map(b=>b.attrs.class),Array(16).fill('agents-batch'));
 assert.deepEqual(batches.map(b=>b.children.flat().length),[...Array(15).fill(10),1]);
 assert.equal(batches.at(-1).style.containIntrinsicBlockSize,'auto calc(var(--row) * 1)');
});
test('leaving the agent route during a batch prevents a stale commit',async()=>{
 const v=setup(1000),pending=v.read();await new Promise(setImmediate);v.signal.aborted=true;
 for(const frame of v.frames.splice(0))frame();await pending;assert.equal(v.commits.length,0);
});
test('small and empty agent reads commit without a frame delay',async()=>{
 for(const count of [0,1,3,50]){const v=setup(count);await v.read();assert.equal(v.frames.length,0);assert.equal(v.commits[0].slice(1).flatMap(b=>b.children.flat()).length,count);}
});

test('shared popovers clamp to the usable viewport including a classic scrollbar',async()=>{
 const app=await uiSource('app.js'),context=vm.createContext({innerWidth:390,innerHeight:900,document:{documentElement:{clientWidth:373}}});
 vm.runInContext(app.slice(app.indexOf('function placePopover('),app.indexOf('function params(')),context);
 const popup={style:{},getBoundingClientRect:()=>({width:180,height:120})},trigger={getBoundingClientRect:()=>({left:350,bottom:40})};
 context.placePopover(popup,trigger);assert.equal(popup.style.left,'185px');assert.equal(popup.style.top,'44px');
 context.document.documentElement.clientWidth=390;context.placePopover(popup,trigger);assert.equal(popup.style.left,'202px');
});
