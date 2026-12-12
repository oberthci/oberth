import {readFile,writeFile} from 'node:fs/promises';
import vm from 'node:vm';
import {launch,check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {checkIssueFacts} from './issue-detail-whole.mjs';
import {measureRuleLayout} from './rule-layout.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures} from './rule-assertions.mjs';
import {headerLabel} from './header-labels.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {inlineFontDraw} from './layout-checks.mjs';

const client=await launch(),results=[];
try {
 for(const [file,fn,path,palette] of [['one-line-rows','oneLineRows','/issues/12154?tab=activity','auto'],['list-rows','listRows','/repos','mono']]) {
  const stop=Symbol('target checked');let reached=false;
  const source=await readFile(new URL('./'+file+'.mjs',import.meta.url),'utf8');
  const context={Buffer,console,workspaceFixture,workspaceInjection,classicScrollbar,inlineFontDraw,check:()=>{},step:()=>{},writeFile:async()=>{},
   issueColumns:async()=>[],scopedRunRows:async()=>[],noRowScrollbars:async()=>{},tallerDraw:async()=>{},
   checkIssueFacts,widerDraw:async()=>({reasons:[{}]}),
   ruleLayout:async(browser,input)=>{
    if(input.width!==320||input.path!==path||input.theme!==palette)return;
    reached=true;
    const before=await measureRuleLayout(browser,input);
    check(!before.failures.length,'unmodified target must pass '+JSON.stringify({input,before}));
    if(file==='one-line-rows') {
     const facts=await checkIssueFacts(browser,input,true);
     check(facts.normal.some(f=>f.key==='Agent'&&f.height>37)&&facts.normal.some(f=>f.key==='Code'&&f.height>37),'whole facts must actually wrap');
     check(facts.normal.find(f=>f.key==='Labels').chips.length===3,'whole-fact check must exercise multiple chips');
     const original=ruleGeometry.toString().replace(".filter(node=>visible(node)&&!node.matches('.page-fact'))",'.filter(visible)');
     check(original!==ruleGeometry.toString(),'G1 removal target absent');
     const removed=ruleFailures(await browser.evaluate('('+original+')(undefined,'+headerLabel.toString()+',{"rowProfile":"workspace"})'));
     check(removed.some(f=>f.rule==='G1'&&f.selector.includes('page-fact')),'restoring G1 for facts must fail');
     results.push({name:'D1 facts are whole values',input,before,removed:removed.filter(f=>f.rule==='G1'),facts});
     for(const [name,css] of [
      ['Agent whole value','.issue-detail-workspace .page-fact .holder-name{flex:none;white-space:nowrap}'],
      ['fixed label column','.issue-detail-workspace .page-side .page-fact:has(.holder){grid-template-columns:max-content minmax(0,1fr)}'],
      ['chips move whole','.issue-detail-workspace .labels{flex-wrap:nowrap}'],
      ['chips never break','.issue-detail-workspace .issue-label{width:5ch;white-space:normal;overflow-wrap:anywhere}'],
      ['readable font','.issue-detail-workspace .issue-label{font-size:10px}'],
     ]) {
      await browser.evaluate(`window.removalSheet=new CSSStyleSheet();removalSheet.replaceSync(${JSON.stringify(css)});document.adoptedStyleSheets=[...document.adoptedStyleSheets,removalSheet]`);
      let failure='';
      try {await checkIssueFacts(browser,input,true);}catch(error){failure=error.message;}
      check(failure.startsWith('every detail fact value is whole'),'whole-fact removal must fail: '+name);
      await browser.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==removalSheet)');
      await checkIssueFacts(browser,input,true);
      results.push({name:'D1 '+name,input,removed:failure,restored:'PASS'});
     }
    } else {
     await browser.evaluate(`window.removalSheet=new CSSStyleSheet();removalSheet.replaceSync('.repository-workspace .repos.needs-attention{grid-template-columns:minmax(0,1fr) max-content}.repository-workspace .repos.needs-attention .row > .repo-why{display:block}');document.adoptedStyleSheets=[...document.adoptedStyleSheets,removalSheet]`);
     const removed=await measureRuleLayout(browser,input);
     check(removed.failures.some(f=>f.rule==='G2'&&f.selector.includes('repos'))&&removed.failures.some(f=>f.rule==='G1'&&f.sideways),'restoring the phone Why column must reproduce G1/G2');
     const shot=await browser.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/repos-removed-320-mono.png',Buffer.from(shot.data,'base64'));
     await browser.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==removalSheet)');
     const restored=await measureRuleLayout(browser,input);
     check(!restored.failures.length,'restored phone columns must pass');
     const after=await browser.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/repos-restored-320-mono.png',Buffer.from(after.data,'base64'));
     results.push({name:'D2 phone columns',input,before,removed,restored});
    }
    throw stop;
   }};
  vm.createContext(context);
  vm.runInContext(source.replace(/^import .+;$/gm,'').replaceAll('export ','')+'\nthis.runInput='+fn,context);
  try {await context.runInput(client);}catch(error){if(error!==stop)throw error;}
  check(reached,'input generator missed '+path);
 }
 await writeFile(client.artifacts+'/uifinal-controls.json',JSON.stringify(results,null,2)+'\n');
 console.log('UIFINAL removal controls: PASS ('+results.length+' controls)');
} finally {await client.close();}
