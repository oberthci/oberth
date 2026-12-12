import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import {test} from 'node:test';
import {launch} from './cdp.mjs';
import {measureRuleLayout} from './rule-layout.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {checkIssueFacts} from './issue-detail-whole.mjs';
import {inlineFontDraw} from './layout-checks.mjs';

const client=await launch();
try {
 for(const {name,file,fn,path,widths,css,select,theme:requiredTheme} of [
  {name:'M1 header breakpoint band',file:'narrow-viewport',fn:'narrowViewport',path:'/repos?view=all',widths:[1215,1219,1220,1221,1225],
   css:'@media (min-width:1215px) and (max-width:1225px){header{min-width:1500px}}',select:f=>f.rule==='G2'&&f.selector==='document'},
  {name:'M4 long repository names',file:'list-rows',fn:'listRows',path:'/runs',widths:[1440],
   css:'@media (min-width:1430px) and (max-width:1450px){.runs .row>.repo{white-space:normal}}',select:f=>f.rule==='G1'&&!f.oneLine},
  // Qualify the event selector so this mutation beats the served page-side
  // and activity-name rules, rather than being ignored by CSS specificity.
  {name:'M7 issue-detail event rows',file:'one-line-rows',fn:'oneLineRows',path:'/issues/12154',widths:[500,519],
   css:'@media (min-width:500px) and (max-width:519px){.issues a.row>*,.issue-event>*,.issue-events .issue-event>*{white-space:normal}}',select:f=>f.rule==='G1'&&f.selector.includes('issue-event')&&(!f.oneLine||f.singleRow===false)},
  {name:'M8 mono-only long repository names',file:'list-rows',fn:'listRows',path:'/runs',widths:[1440],theme:'mono',
   css:'@media (min-width:1430px) and (max-width:1450px){[data-theme=mono] .runs .row>.repo{white-space:normal}}',select:f=>f.rule==='G1'&&f.singleRow===false},
  {name:'M9 color-only header overflow',file:'narrow-viewport',fn:'narrowViewport',path:'/repos?view=all',widths:[1220],theme:'color',
   css:'@media (min-width:1215px) and (max-width:1225px){[data-theme=color] header{min-width:1500px}}',select:f=>f.rule==='G2'&&f.selector==='document'},
  {name:'mono workspace event rows',file:'one-line-rows',fn:'oneLineRows',path:'/issues/12154',widths:[500,519],theme:'mono',
   css:'@media (min-width:500px) and (max-width:519px){[data-theme=mono] .issue-events .issue-event>*{white-space:normal}}',select:f=>f.rule==='G1'&&f.selector.includes('issue-event')&&f.singleRow===false},
 ])await test(name+' uses the actual input generator and shared predicate',async()=>{
  const seen=new Set(),stop=Symbol('all target inputs checked');let clippedChipsChecked=false;
  const source=await readFile(new URL('./'+file+'.mjs',import.meta.url),'utf8');
  // Let known base findings and unrelated feature checks continue. The actual
  // input generator, browser fixture, shared probe and rule predicates run.
  const context={process:{argv:[]},performance,Buffer,console:{log(){}},writeFile:async()=>{},step:()=>{},check:()=>{},
   workspaceFixture,workspaceInjection,checkIssueFacts,inlineFontDraw,issueColumns:async()=>[],statusFacts:async()=>[],
   noRowScrollbars:async()=>{},tallerDraw:async()=>{},widerDraw:async()=>({reasons:[{}]}),
   ruleLayout:async(browser,input)=>{
    if(file==='one-line-rows'&&input.path==='/issues?view=all'&&input.width===680){
     assert.ok(!(await measureRuleLayout(browser,input)).failures.some(f=>f.rule==='G1'),'clipped auxiliary chips must retain the original one-line row contract');clippedChipsChecked=true;
    }
    if(requiredTheme&&(input.theme||input.palette)!==requiredTheme)return;
    if(input.path!==path||!widths.includes(input.width)||seen.has(input.width))return;
    const before=await measureRuleLayout(browser,input);
    assert.ok(!before.failures.some(select),'unmodified target must pass the selected rule');
    await browser.evaluate(`window.inputMutation=new CSSStyleSheet();inputMutation.replaceSync(${JSON.stringify(css)});document.adoptedStyleSheets=[...document.adoptedStyleSheets,inputMutation]`);
    const changed=await measureRuleLayout(browser,input);
    await browser.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==inputMutation)');
    assert.ok(changed.failures.some(select),'mutation must fail the shared rule at '+input.width);
    assert.ok(!(await measureRuleLayout(browser,input)).failures.some(select),'restoring the CSS must clear the finding');
    seen.add(input.width);if(seen.size===widths.length)throw stop;
   }};
  vm.createContext(context);
  vm.runInContext(source.replace(/^import .+;$/gm,'').replaceAll('export ','')+'\nthis.runInput='+fn,context);
  try {await context.runInput(client);}catch(error){if(error!==stop)throw error;}
  assert.deepEqual([...seen].sort((a,b)=>a-b),widths,'every target input must call the shared rule');
  if(file==='one-line-rows')assert.ok(clippedChipsChecked);
 });
} finally {await client.close();}
