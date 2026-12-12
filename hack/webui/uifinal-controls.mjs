import {readFile,writeFile} from 'node:fs/promises';
import vm from 'node:vm';
import {launch,check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {checkIssueFacts,wholeDetailValue} from './issue-detail-whole.mjs';
import {measureRuleLayout} from './rule-layout.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures} from './rule-assertions.mjs';
import {headerLabel} from './header-labels.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {inlineFontDraw} from './layout-checks.mjs';
import {tallerDraw} from './one-line-rows.mjs';

const client=await launch(),results=[];
try {
 for(const [file,fn,path,palette] of [['one-line-rows','oneLineRows','/issues/12154?tab=activity','auto'],['list-rows','listRows','/repos','mono']]) {
  const stop=Symbol('target checked');let reached=false;
  const source=await readFile(new URL('./'+file+'.mjs',import.meta.url),'utf8');
  const context={Buffer,console,workspaceFixture,workspaceInjection,classicScrollbar,inlineFontDraw,wholeDetailValue,check:()=>{},step:()=>{},writeFile:async()=>{},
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
     const original=ruleGeometry.toString().replace(".filter(node=>visible(node)&&!node.matches('.issue-detail-workspace .page-fact'))",'.filter(visible)');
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
      ['hidden Agent','.issue-detail-workspace .holder-name{visibility:hidden}'],
      ['hidden chip','.issue-detail-workspace .issue-label{visibility:hidden}'],
      ['invisible value','.issue-detail-workspace .fact-value{opacity:0}'],
      ['invisible ancestor','.issue-detail-workspace .page-side{opacity:0}'],
      ['transparent text','.issue-detail-workspace .fact-value,.issue-detail-workspace .fact-value *{color:transparent!important}'],
      ['hidden content','.issue-detail-workspace .fact-value{content-visibility:hidden}'],
     ]) {
      await browser.evaluate(`window.removalSheet=new CSSStyleSheet();removalSheet.replaceSync(${JSON.stringify(css)});document.adoptedStyleSheets=[...document.adoptedStyleSheets,removalSheet]`);
      let failure='';
      try {await checkIssueFacts(browser,input,true);}catch(error){failure=error.message;}
      check(failure.startsWith('every detail fact value is whole'),'whole-fact removal must fail: '+name);
      await browser.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==removalSheet)');
      await checkIssueFacts(browser,input,true);
      results.push({name:'D1 '+name,input,removed:failure,restored:'PASS'});
     }
     await browser.evaluate(`window.emptyFact=[...document.querySelectorAll('.page-fact')].find(row=>row.firstElementChild.textContent==='Agent').lastElementChild;window.emptyChildren=[...emptyFact.childNodes];emptyFact.replaceChildren()`);
     let emptyFailure='';try{await checkIssueFacts(browser,input);}catch(error){emptyFailure=error.message;}
     check(emptyFailure.startsWith('every detail fact value is whole'),'empty fact value must fail');
     await browser.evaluate('emptyFact.replaceChildren(...emptyChildren)');await checkIssueFacts(browser,input);
     results.push({name:'D1 empty fact value',input,removed:emptyFailure,restored:'PASS'});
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
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:700,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/status','.server-facts');await client.evaluate('screen.reading');
 const statusInput={path:'/status',width:700,rowProfile:'lists'};
 const statusBefore=await measureRuleLayout(client,statusInput);check(!statusBefore.failures.length,'Status baseline must pass');
 await client.evaluate(`window.statusMutation=new CSSStyleSheet();statusMutation.replaceSync('.server-facts .page-fact:is(:nth-child(2),:nth-child(3)){block-size:auto;height:auto}.server-facts .page-fact:is(:nth-child(2),:nth-child(3))>.fact-value{white-space:normal;overflow-wrap:anywhere;max-width:6ch;height:auto;overflow:visible}');document.adoptedStyleSheets=[...document.adoptedStyleSheets,statusMutation]`);
 const statusRemoved=await measureRuleLayout(client,statusInput);check(statusRemoved.failures.some(f=>f.rule==='G1'&&f.selector.includes('page-fact')),'wrapped Status facts must fail G1');
 const broad=ruleGeometry.toString().replace("!node.matches('.issue-detail-workspace .page-fact')","!node.matches('.page-fact')");
 check(broad!==ruleGeometry.toString(),'Status scope removal target absent');
 const broadStatus=ruleFailures(await client.evaluate('('+broad+')(undefined,'+headerLabel.toString()+', {rowProfile:"lists"})'));
 check(!broadStatus.some(f=>f.rule==='G1'&&f.selector.includes('page-fact')),'the overbroad exclusion must reproduce lost Status coverage');
 await client.evaluate('document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==statusMutation)');
 check(!(await measureRuleLayout(client,statusInput)).failures.length,'restored Status facts must pass');
 results.push({name:'Status facts remain G1 rows',input:statusInput,before:statusBefore,removed:statusRemoved,overbroad:broadStatus,restored:'PASS'});
 await client.evaluate(`document.querySelector('.server-facts .page-fact > :first-child').style.transform='translateX(40px)'`);
 const statusOverlap=await measureRuleLayout(client,statusInput);check(statusOverlap.failures.some(f=>f.rule==='G1'&&f.beside===false),'Status label/value overlap must fail G1');
 await client.evaluate(`document.querySelector('.server-facts .page-fact > :first-child').removeAttribute('style')`);
 check(!(await measureRuleLayout(client,statusInput)).failures.length,'restored Status alignment must pass');
 results.push({name:'Status keeps the beside predicate live',input:statusInput,removed:statusOverlap,restored:'PASS'});
 await client.evaluate(`statusMutation.replaceSync('.server-facts .page-fact{block-size:auto;min-height:37px;padding-block:7px}.server-facts .fact-value{display:block;height:auto;line-height:1}');document.adoptedStyleSheets=[...document.adoptedStyleSheets,statusMutation];window.statusProbe=document.createElement('span');statusProbe.textContent='X';statusProbe.style.cssText='display:inline-block;height:1em;font-size:16px';document.querySelector('.server-facts .fact-value').append(statusProbe)`);
 let stressFailure='';try{await tallerDraw(client,statusInput);}catch(error){stressFailure=error.message;}
 check(stressFailure.startsWith('row height depends on font metrics'),'Status facts must remain in font stress');
 const broadDrawSource=tallerDraw.toString().replace("!row.matches('.issue-detail-workspace .page-fact')","!row.matches('.page-fact')");
 check(broadDrawSource!==tallerDraw.toString(),'font-stress scope removal target absent');
 await vm.runInNewContext('('+broadDrawSource+')',{check,inlineFontDraw})(client,statusInput);
 await client.evaluate('statusProbe.remove();document.adoptedStyleSheets=document.adoptedStyleSheets.filter(sheet=>sheet!==statusMutation)');await tallerDraw(client,statusInput);
 results.push({name:'Status facts retain font stress',input:statusInput,removed:stressFailure,restored:'PASS'});
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/repos','.repos');await client.evaluate('theme("mono")');
 const headerStates=[];
 for(const palette of ['auto','light','dark','mono','color'])for(const selected of [null,[]]){
  await client.evaluate(`theme(${JSON.stringify(palette)});upstreamSelection=${JSON.stringify(selected)};paintUpstreams()`);
  const state=await measureRuleLayout(client);check(!state.failures.length,'phone header must keep all/none whole '+JSON.stringify({palette,selected,state}));headerStates.push({palette,selected,...state});
 }
 await client.evaluate('theme("mono");upstreamSelection=null;paintUpstreams()');
 results.push({name:'header all and none states',width:320,states:headerStates});
 const headerInput={path:'/repos',width:320,theme:'mono'};
 check(!(await measureRuleLayout(client,headerInput)).failures.length,'phone header must pass');
 await client.evaluate(`for(const node of document.querySelectorAll('#upstream-toggle,#theme,#signout'))node.style.paddingInline='5px';Object.assign(document.querySelector('#upstream-toggle').style,{whiteSpace:'normal',width:'65px',maxWidth:'65px'})`);
 const headerRemoved=await measureRuleLayout(client,headerInput);
 check(headerRemoved.failures.some(f=>f.rule==='G10'&&f.text.toLowerCase().includes('upstreams: all')),'wrapped upstream control must fail');
 await client.evaluate(`for(const node of document.querySelectorAll('#upstream-toggle,#theme,#signout'))node.removeAttribute('style')`);
 check(!(await measureRuleLayout(client,headerInput)).failures.length,'restored header must pass');
 results.push({name:'upstream control stays one line',input:headerInput,removed:headerRemoved,restored:'PASS'});
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:360,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/status','.setting-row');await client.evaluate('theme("mono");document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))');
 check(!(await measureRuleLayout(client)).failures.length,'painted Status header must fit');
 await client.evaluate(`document.querySelector('#header-jump input').placeholder='Jump to a repo'`);
 const placeholderRemoved=await measureRuleLayout(client);
 check(placeholderRemoved.failures.some(f=>f.rule==='G10'&&f.placeholder&&f.clipped),'oversized Status placeholder must fail after paint');
 await client.evaluate('fitHeaderJump()');check(!(await measureRuleLayout(client)).failures.length,'fitted Status placeholder must pass');
 results.push({name:'Status placeholder after layout',width:360,removed:placeholderRemoved,restored:'PASS'});
 await writeFile(client.artifacts+'/uifinal-controls.json',JSON.stringify(results,null,2)+'\n');
 console.log('UIFINAL removal controls: PASS ('+results.length+' controls)');
} finally {await client.close();}
