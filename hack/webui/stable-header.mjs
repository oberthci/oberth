import {check,deadline} from './cdp.mjs';

// The removed Detail/disclosure layout has no checks here. Pin the new header and live log nodes.
export async function stableHeader(client) {
 const results=[];
 for(const width of [1440,375])for(const theme of ['auto','light','dark','mono','color']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/22222222','.terminal pre');
  await deadline('stable log output',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.terminal pre').textContent)resolve();else requestAnimationFrame(test);};test();})`));
  const result=await client.evaluate(`(async()=>{
   theme(${JSON.stringify(theme)});await screen.reading;
   const output=document.querySelector('.terminal pre'),node=output.firstChild,range=document.createRange(),head=document.querySelector('.run-head'),line=document.querySelector('.log-line');
   range.setStart(node,0);range.setEnd(node,Math.min(node.textContent.length,8));getSelection().removeAllRanges();getSelection().addRange(range);
   const selected=getSelection().toString(),height=head.getBoundingClientRect().height,original=fetch;
   window.fetch=async(path,options)=>{const response=await original(path,options);if(new URL(path,location.href).pathname!=='/api/runs/22222222')return response;const run=await response.json();run.steps.find(step=>step.plan_path==='x-test').detail='Failure evidence: <script>plain diagnostic text</script>. '+ 'Complete context '.repeat(16);return new Response(JSON.stringify(run));};
   try {await screen.read();return {same:output===document.querySelector('.terminal pre')&&node===output.firstChild,selected,after:getSelection().toString(),height,afterHeight:head.getBoundingClientRect().height,line:document.querySelector('.log-line').getBoundingClientRect().height,detail:document.querySelector('.step-reason').textContent,executed:!!window.uiInjected,overflow:document.documentElement.scrollWidth>innerWidth};}
   finally {window.fetch=original;getSelection().removeAllRanges();}
  })()`);
  check(result.same&&result.selected===result.after&&result.selected.length&&result.height===result.afterHeight&&result.line===42&&!result.overflow,'design A refresh detached a log or moved the header '+JSON.stringify({width,theme,result}));
  check(result.detail.includes('<script>plain diagnostic text</script>')&&!result.executed,'step diagnostic was hidden or interpreted as markup '+JSON.stringify(result));
  results.push({width,theme,...result});
 }
 return results;
}
