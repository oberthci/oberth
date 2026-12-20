import assert from 'node:assert/strict';
import {readFile,writeFile} from 'node:fs/promises';
import vm from 'node:vm';
import {test} from 'node:test';
import {launch} from './cdp.mjs';
import {measureRuleLayout} from './rule-layout.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {checkIssueFacts} from './issue-detail-whole.mjs';
import {inlineFontDraw} from './layout-checks.mjs';
import {runsDirectly} from './removal-controls.mjs';

let client;const results=[];
// Each control injects its CSS into the page at run time; none has a source target.
export const controls=[
  {name:'M1 header breakpoint band',file:'narrow-viewport',fn:'narrowViewport',path:'/repos?view=all',widths:[1215,1219,1220,1221,1225],
   inject:'@media (min-width:1215px) and (max-width:1225px){header{min-width:1500px}}',select:f=>f.rule==='G2'&&f.selector==='document'},
  {name:'M2 nested issue title mutation',file:'one-line-rows',fn:'oneLineRows',path:'/issues?q=is:open',widths:[500,519],effective:false,
   inject:'@media (min-width:500px) and (max-width:519px){.issues .title{white-space:normal}}',select:f=>f.rule==='G1'},
  {name:'M3 hidden run ref mutation',file:'list-rows',fn:'listRows',path:'/runs',widths:[760,899],effective:false,
   inject:'@media (min-width:760px) and (max-width:899px){.runs .ref{white-space:normal}}',select:f=>f.rule==='G1'},
  {name:'M4 long repository names',file:'list-rows',fn:'listRows',path:'/runs',widths:[1440],
   inject:'@media (min-width:1430px) and (max-width:1450px){.runs .row>.repo{white-space:normal}}',select:f=>f.rule==='G1'&&!f.oneLine},
  {name:'M5 issue width mutation',file:'one-line-rows',fn:'oneLineRows',path:'/issues?q=is:open',widths:[500,519],effective:false,
   inject:'@media (min-width:500px) and (max-width:519px){.issues{min-width:700px}}',select:f=>f.rule==='G2'},
  {name:'M6 repository phone minimum',file:'narrow-viewport',fn:'narrowViewport',path:'/repos?view=all',widths:[359,360],
   inject:'@media (min-width:355px) and (max-width:365px){.repos{min-width:500px}}',select:f=>f.rule==='G2'},
  // Qualify the event selector so this mutation beats the served page-side
  // and activity-name rules, rather than being ignored by CSS specificity.
  {name:'M7 issue-detail event rows',file:'one-line-rows',fn:'oneLineRows',path:'/issues/12154?tab=activity',widths:[500,519],
   inject:'@media (min-width:500px) and (max-width:519px){.issues a.row>*,.issue-event>*,.issue-events .issue-event>*{white-space:normal}}',select:f=>f.rule==='G1'&&f.selector.includes('issue-event')&&(!f.oneLine||f.singleRow===false)},
  {name:'M8 dark long repository names',file:'list-rows',fn:'listRows',path:'/runs',widths:[1440],theme:'dark',
   inject:'@media (min-width:1430px) and (max-width:1450px){[data-theme=dark] .runs .row>.repo{white-space:normal}}',select:f=>f.rule==='G1'&&f.singleRow===false},
  {name:'M9 light header overflow',file:'narrow-viewport',fn:'narrowViewport',path:'/repos?view=all',widths:[1220],theme:'light',
   inject:'@media (min-width:1215px) and (max-width:1225px){[data-theme=light] header{min-width:1500px}}',select:f=>f.rule==='G2'&&f.selector==='document'},
  {name:'dark workspace event rows',file:'one-line-rows',fn:'oneLineRows',path:'/issues/12154?tab=activity',widths:[500,519],theme:'dark',
   inject:'@media (min-width:500px) and (max-width:519px){[data-theme=dark] .issue-events .issue-event>*{white-space:normal}}',select:f=>f.rule==='G1'&&f.selector.includes('issue-event')&&f.singleRow===false},
];
if(runsDirectly(import.meta.url)){
client=await launch();
try {
 for(const {name,file,fn,path,widths,inject:css,select,theme:requiredTheme,effective=true} of controls)await test(name+' uses the actual input generator and shared predicate',async()=>{
  const seen=new Set(),stop=Symbol('all target inputs checked');let clippedChipsChecked=false;
  const source=await readFile(new URL('./'+file+'.mjs',import.meta.url),'utf8');
  const imports={};
  for(const match of source.matchAll(/^import .+ from ['"]([^'"]+)['"];$/gm))Object.assign(imports,await import(match[1].startsWith('.')?new URL(match[1],import.meta.url):match[1]));
  const context={...imports,process:{argv:[]},performance,Buffer,console:{log(){}},writeFile:async()=>{},step:()=>{},check:()=>{},
   workspaceFixture,workspaceInjection,checkIssueFacts,inlineFontDraw,issueColumns:async()=>[],statusFacts:async()=>[],
   noRowScrollbars:async()=>{},tallerDraw:async()=>{},widerDraw:async()=>({reasons:[{}]}),
   ruleLayout:async(browser,input)=>{
    if(file==='one-line-rows'&&input.path==='/issues?q=is:open'&&input.width===680){
     assert.ok(!(await measureRuleLayout(browser,input)).failures.some(f=>f.rule==='G1'),'clipped auxiliary chips must retain the original one-line row contract');clippedChipsChecked=true;
     if(seen.size===widths.length)throw stop;
    }
    if(requiredTheme&&(input.theme||input.palette)!==requiredTheme)return;
    if(input.path!==path||!widths.includes(input.width)||seen.has(input.width))return;
    const before=await measureRuleLayout(browser,input);
    assert.ok(!before.failures.some(select),'unmodified target must pass the selected rule');
    await browser.evaluate(`window.inputMutation=new CSSStyleSheet();inputMutation.replaceSync(${JSON.stringify(css)});document.adoptedStyleSheets=[...document.adoptedStyleSheets,inputMutation]`);
    const changed=await measureRuleLayout(browser,input);
    await browser.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==inputMutation)');
    assert.equal(changed.failures.some(select),effective,'mutation effect differs at '+input.width);
    results.push({name,input,effective,before,changed});
    assert.ok(!(await measureRuleLayout(browser,input)).failures.some(select),'restoring the CSS must clear the finding');
    seen.add(input.width);if(seen.size===widths.length&&(file!=='one-line-rows'||clippedChipsChecked))throw stop;
   }};
  vm.createContext(context);
  vm.runInContext(source.replace(/^import .+;$/gm,'').replaceAll('export ','')+'\nthis.runInput='+fn,context);
  if(file==='narrow-viewport'){context.headerJumpLabels=async()=>[];context.openJumpList=async()=>[];context.headerPaintFit=async()=>[];}
  try {await context.runInput(client);}catch(error){if(error!==stop)throw error;}
  assert.deepEqual([...seen].sort((a,b)=>a-b),widths,'every target input must call the shared rule');
  if(file==='one-line-rows')assert.ok(clippedChipsChecked);
 });
 await writeFile(client.artifacts+'/rule-input-controls.json',JSON.stringify(results,null,2)+'\n');
} finally {await client.close();}
}
