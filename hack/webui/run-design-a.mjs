import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

// Production-shaped logical steps, including parallel siblings and a blocked successor.
const fixture = `
window.designState='passed';const designFetch=fetch;
window.fetch=async(path,options)=>{
 const url=new URL(path,location.href),at=Date.parse('2026-11-16T14:00:00Z');
 if(url.pathname==='/mcp'&&JSON.parse(options.body).params.name==='run_hold_list')return new Response(JSON.stringify({result:{structuredContent:{holds:designState==='failed'?[{step:'contrast',pod_uid:'contrast-uid',hold_generation:7,ttl_seconds:252,remaining_seconds:252,actionable:true,pod_name:'contrast-pod',remedy:'Push the fix with -o oberth.resume=1, or resume from here.'}]:[]}}}));
 if(['/api/runs/22222222/logs','/api/runs/22222222/containerlog'].includes(url.pathname))return new Response(JSON.stringify({content:'$ go test ./...\\nOK: complete output\\nFAIL: contrast below 4.5:1\\n'+'wide '.repeat(100)+'\\n',usage:{body:{logical:819,allocated:819},index:{logical:12,allocated:12}},meta:{follow:false}}));
 const response=await designFetch(path,options);
 if(url.pathname!=='/api/runs/22222222')return response;
 const run=await response.json(),names=['format','vet','unit','palette','contrast','render','docs'];
 run.steps=names.map((name,i)=>({plan_path:name,name,status:designState==='failed'&&i===4?'held':designState==='failed'&&i===6?'skipped':'passed',started_at:new Date(at+i*6000).toISOString(),finished_at:new Date(at+i*6000+6000).toISOString(),credential_intent:i===2,assist_state:i===2?'resumed, passed':'',parallel_group:i===1||i===2?1:i===4||i===5?2:0,attempt_count:1,attempts:[{node_id:name,pod_name:name+'-pod',status:'passed'}],logs:[{node_id:name,pod_name:name+'-pod',container:'main'}],display_reason:designState==='failed'&&i===4?'Exited with code 1.':designState==='failed'&&i===6?'Not run: it needs contrast.':'',detail:designState==='failed'&&i===4?'One colour is below 4.5:1 on white.':''}));
 if(designState==='failed'){run.steps[6].started_at=null;run.steps[6].finished_at=null;run.steps[6].attempts=[];run.steps[6].logs=[];run.steps[6].attempt_count=0;}
 Object.assign(run,{status:designState==='failed'?'running':'passed',held:designState==='failed',repo:'origin/team/oberth-colors',ref:'refs/heads/feature/kelly-008800',step_count:7,steps_planned_exact:true,passed:designState==='failed'?5:7,failed:0,running:designState==='failed'?1:0,issues:[{id:42,title:'Fix contrast'}],display_reason:'',next:null,advisory:'',assist_requested:false,findings:[],assistance_header:null,started_at:new Date(at).toISOString(),finished_at:new Date(at+97000).toISOString()});
 delete run.next_step_offset;return new Response(JSON.stringify(run));
};`;

export async function runDesignA(client) {
 await reasonActions(client);
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:fixture}),results=[];
 try {
  await client.loaded('/runs/22222222','.log-line');
  const unavailable=await client.evaluate(`(()=>{releaseActions(screen);return document.querySelector('.log-tools button').disabled;})()`);
  check(unavailable,'action refresh enabled an unavailable step retry');
  for(const width of [1440,1000,700,375,320])for(const theme of ['dark','light'])for(const state of ['passed','failed']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs/22222222','.steps a.row');
   await client.evaluate(`(async()=>{designState=${JSON.stringify(state)};theme(${JSON.stringify(theme)});await route();})()`);
   await deadline('design A log',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.terminal pre')?.textContent.includes('complete output'))resolve();else requestAnimationFrame(test);};test();})`));
   for(const font of ['Nimbus Sans,Noto Mono','Liberation Sans,Liberation Mono'])for(const gutter of [15,17]) {
    await classicScrollbar(client,gutter);
    const metrics=await client.evaluate(`(async()=>{
     const [sans,mono]=${JSON.stringify(font)}.split(',');main.style.fontFamily=sans;main.style.setProperty('--mono',mono);await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
     const header=document.querySelector('.loghead .log-line'),rail=document.querySelector('.steps-head'),log=document.querySelector('.run-workspace > .log'),rows=[...document.querySelectorAll('.steps a.row')];
     const rect=node=>node?.getBoundingClientRect(),visible=node=>node?.checkVisibility()&&rect(node).width>0;
     const texts=header?[...header.querySelectorAll('h2,.step-status,.step-start,.step-attempt,.step-size,.step-pod,.log-tools > *')].filter(visible):[];
     const baseline=node=>{const walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT,{acceptNode:text=>text.textContent.trim()&&text.parentElement.checkVisibility()&&text.parentElement.tagName!=='OPTION'?NodeFilter.FILTER_ACCEPT:NodeFilter.FILTER_SKIP}),text=walker.nextNode(),range=document.createRange();if(text)range.selectNodeContents(text);return text?range.getBoundingClientRect().bottom:0;};
     return {overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,rows:rows.map(row=>({key:row.dataset.key,height:rect(row).height,current:row.getAttribute('aria-current'),cells:[...row.children].filter(visible).length})),logs:document.querySelectorAll('.run-workspace > .log').length,
      removed:!!document.querySelector('.run-workspace aside,.run-head details,.log details,.log [aria-label="Attempt or container"],[aria-label="Step views"]'),retained:main.textContent.includes('Retained logs:'),
      headHeight:rect(header)?.height,railHeight:rect(rail)?.height,headTop:rect(header)?.top,railTop:rect(rail)?.top,logLeft:rect(log)?.left,railRight:rect(document.querySelector('.steps'))?.right,
      selected:rows.find(row=>row.getAttribute('aria-current')==='step')?.dataset.key,heading:header?.querySelector('h2')?.textContent,baseline:texts.map(baseline),tools:header?[...header.parentElement.querySelectorAll('.log-tools > *, .step-more > *')].filter(visible).map(node=>({text:node.textContent,height:rect(node).height})):[],
      factsHeight:document.querySelector('.run-facts')?.getBoundingClientRect().height,facts:document.querySelector('.run-facts')?.textContent,issue:[...document.querySelectorAll('.run-facts a')].find(link=>new URL(link.href).pathname==='/issues/42')?.textContent,attemptSelect:!!document.querySelector('.step-attempt select'),reason:document.querySelector('.step-reason')?.textContent,
      dots:getComputedStyle(document.querySelector('.terminal'),'::before').content,logText:document.querySelector('.terminal pre')?.textContent,wrapped:getComputedStyle(document.querySelector('.terminal pre')).whiteSpace,commands:CSS.highlights.get('log-command')?.size,errors:CSS.highlights.get('log-error')?.size,factHomes:[...main.querySelectorAll('.step-status,.step-start,.step-attempt,.step-size,.step-pod')].every(node=>node.closest('.loghead')),numbers:document.querySelector('.gutter').textContent,gutterHeight:document.querySelector('.gutter').getBoundingClientRect().height,outputHeight:document.querySelector('.terminal pre').getBoundingClientRect().height,marks:[...document.querySelector('.steps [data-key="unit"] .step-label').children].map(node=>node.className),groups:[...document.querySelectorAll('.parallel-rail')].map(node=>node.getBoundingClientRect().width),lineHeight:parseFloat(getComputedStyle(document.querySelector('.terminal pre')).lineHeight)};
    })()`);
    check(!metrics.removed&&!metrics.retained,'design A removed parts remain '+JSON.stringify({width,theme,state,metrics}));
    check(!metrics.overflow&&metrics.logs===1&&metrics.rows.length===7&&metrics.rows.every(row=>row.height===36&&row.cells===3),'design A rail/log/frame invalid '+JSON.stringify({width,theme,state,font,gutter,metrics}));
    check(metrics.headHeight===42&&metrics.railHeight===42&&Math.max(...metrics.baseline)-Math.min(...metrics.baseline)<2,'design A header is not one 42px baseline '+JSON.stringify({width,theme,state,font,gutter,metrics}));
    check(width<700?metrics.headTop>metrics.railTop:Math.abs(metrics.headTop-metrics.railTop)<2&&metrics.logLeft>metrics.railRight,'design A rail/log placement wrong '+JSON.stringify({width,theme,metrics}));
    check(metrics.heading===metrics.selected&&metrics.selected===(state==='failed'?'contrast':'docs')&&!metrics.attemptSelect,'design A default selection/attempt wrong '+JSON.stringify(metrics));
    check(metrics.marks.join('|')==='step-name|assist-mark fixed|secret'&&metrics.groups.length===2&&metrics.groups.every(width=>width===1),'design A owner marks or group rails missing '+JSON.stringify(metrics));
    check(metrics.tools.length===(width>=700&&state==='failed'?4:3)&&metrics.tools.every(tool=>tool.height===24)&&metrics.tools[0].text===(state==='failed'?'Resume from here':'Rerun from here'),'design A tools wrong '+JSON.stringify(metrics));
    check(metrics.factsHeight===20&&metrics.facts?.includes('steps passed')&&metrics.issue==='#42'&&metrics.dots==='none'&&metrics.wrapped==='pre-wrap','design A run facts/log chrome wrong '+JSON.stringify(metrics));
    check(metrics.commands===1&&metrics.errors===1&&metrics.factHomes&&metrics.numbers.replace(/\n+/g,'\n')==='1\n2\n3\n4\n'&&metrics.numbers.length>8&&Math.abs(metrics.gutterHeight-metrics.outputHeight)<1,'design A log facts, tinting or wrapped numbers wrong '+JSON.stringify(metrics));
    if(state==='failed')check(metrics.reason?.includes('Exited with code 1.')&&metrics.reason.includes('now')&&!metrics.reason.includes('252s left')&&metrics.reason.includes('-o oberth.resume=1'),'design A held reason lost '+JSON.stringify(metrics));
   }
   const shot=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true});
   await writeFile(`${client.artifacts}/design-a-${state}-${theme}-${width}.png`,Buffer.from(shot.data,'base64'));
   results.push({width,theme,state});
  }
  results.push({actions:await logActions(client)});
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

async function logActions(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 const result=await deadline('design A log actions',()=>client.evaluate(`(async()=>{
  const original=fetch,calls=[],reads=[];window.designActionCalls=calls;designState='failed';
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/mcp'){
    const request=JSON.parse(options.body);if(['run_resume','run_hold_release'].includes(request.params.name)){calls.push(request.params);return new Response(JSON.stringify({result:{structuredContent:{}}}));}
   }
   if(url.pathname==='/api/runs/22222222/logs'&&url.searchParams.get('node_id')!=='contrast-one')reads.push('step:'+url.searchParams.get('step')+':'+url.searchParams.get('node_id'));
   if(url.pathname==='/api/runs/22222222/logs'&&url.searchParams.get('node_id')==='contrast-one'||url.pathname==='/api/runs/22222222/containerlog'){reads.push(url.searchParams.get('node_id'));return new Response(JSON.stringify({content:'earlier attempt output\\n',containers:[{node_id:'contrast-one',container:'init-artifact-oberth'}],meta:{follow:false}}));}
   const response=await original(path,options);
   if(url.pathname!=='/api/runs/22222222')return response;
   const run=await response.json(),step=run.steps.find(step=>step.name==='contrast');step.attempt_count=2;
   step.attempts=[{node_id:'contrast-one',pod_name:'first-pod'},{node_id:'contrast-two',pod_name:'last-pod'}];
   step.logs=[{node_id:'contrast-one',container:'init-artifact-oberth'},{node_id:'contrast-two',container:'main'}];return new Response(JSON.stringify(run));
  };
  try {
   window.designActionPhase='route';await route();await new Promise(resolve=>{const test=()=>{if(!screen.logBusy&&document.querySelector('.terminal pre')?.textContent)resolve();else requestAnimationFrame(test);};test();});
   window.designActionPhase='select';const select=document.querySelector('.step-attempt select'),initial=select.value;
   select.value='0';select.dispatchEvent(new Event('change'));const cleared=document.querySelector('.terminal pre').textContent==='';
   await new Promise(resolve=>{const test=()=>{if(document.querySelector('.terminal pre').textContent==='earlier attempt output\\n')resolve();else requestAnimationFrame(test);};test();});
   window.designActionPhase='retain';await screen.read();const retained=document.querySelector('.step-attempt select').value,pod=document.querySelector('.step-pod').textContent;
   const output=document.querySelector('.terminal pre').textContent;
   Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.designCopied=text;}}});
   [...document.querySelectorAll('.log-tools button')].find(button=>button.textContent==='Copy').click();
   [...document.querySelectorAll('.log-tools button')].find(button=>button.textContent==='Raw').click();
   const raw=document.querySelector('dialog.raw-log').textContent;document.querySelector('dialog.raw-log').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true,cancelable:true}));const stayed=!document.querySelector('dialog.raw-log[open]')&&location.pathname==='/runs/22222222';if(!stayed)throw Error('Raw Escape left the run');
   window.designActionPhase='resume';document.querySelector('.log-tools .primary').click();
   await new Promise(resolve=>{const test=()=>{if(calls.length&&!screen.reading&&!screen.actionPending)resolve();else requestAnimationFrame(test);};test();});
   window.designActionPhase='release';window.prompt=()=> 'other';[...document.querySelectorAll('.log-tools button')].find(button=>button.textContent==='Release').click();
   await new Promise(resolve=>{const test=()=>{if(calls.length===2&&!screen.reading&&!screen.actionPending)resolve();else requestAnimationFrame(test);};test();});
   window.designActionPhase='not-run';document.querySelector('.steps [data-key="docs"]').click();
   return {initial,retained,pod,cleared,stayed,reads,raw,copied:window.designCopied,output,calls,notRun:document.querySelector('.step-reason').textContent,hidden:document.querySelector('.terminal').hidden,headers:document.querySelectorAll('.log-line').length};
  } finally {window.fetch=original;}
 })()`),10000).catch(async error=>{error.message+=' '+JSON.stringify(await client.evaluate(`({phase:window.designActionPhase,calls:window.designActionCalls,reading:!!screen.reading,pending:screen.actionPending,notice:notice.textContent})`));throw error;});
 check(result.cleared&&result.initial==='1'&&result.retained==='0'&&result.pod==='pod first-pod'&&result.reads.join(',')==='step:contrast:contrast-two,contrast-one','attempt selection lost source or live selection '+JSON.stringify(result));
 check(result.stayed&&result.raw.includes('init-artifact-oberth')&&result.raw.includes('earlier attempt output')&&result.copied===result.output&&result.headers===1,'Raw/Copy lost failure source or raw text '+JSON.stringify(result));
 check(result.calls[0].name==='run_resume'&&JSON.stringify(result.calls[0].arguments)===JSON.stringify({id:'22222222222222222222222222222222',step:'contrast',pod_uid:'contrast-uid',hold_generation:7}),'resume lost its live hold identity '+JSON.stringify(result.calls));
 check(result.calls[1].name==='run_hold_release'&&result.calls[1].arguments.category==='other'&&result.calls[1].arguments.step==='contrast','release lost category or selected step '+JSON.stringify(result.calls));
 check(result.hidden&&result.notRun.includes('Not run: it needs contrast.'),'not-run step opened a log or lost its cause '+JSON.stringify(result));
 return result;
}

async function reasonActions(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:500,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs/22222222','.step-reason');await client.evaluate('screen.reading');
 for(const width of [500,320,700,400]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
  const actions=await client.evaluate(`(()=>{
   const nodes=[...document.querySelectorAll('.step-reason button')].filter(n=>n.checkVisibility());
   return nodes.map(n=>{const r=n.getBoundingClientRect();return {text:n.textContent,left:r.left,right:r.right,top:r.top,bottom:r.bottom};});
  })()`);
  if(width<700)check(actions.length===2&&actions[0].text==='Release'&&actions[1].text==='Rerun and hold failed step'&&(actions[1].left-actions[0].right>=4||actions[1].top-actions[0].bottom>=0),'step reason actions must stay separated in stable order '+JSON.stringify({width,actions}));
  else check(actions.length===1&&actions[0].text==='Rerun and hold failed step','desktop Release must remain in the tools');
 }
}
