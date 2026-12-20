import {vocabularyFailures} from './rule-assertions.mjs';
import {launch,check,deadline,pause} from './cdp.mjs';

export async function heldLog() {
 const results=[];
 for(const eof of [false,true]) {
  const client=await launch({env:{OBERTH_UI_HELD_LOG:'1'},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/held-log-'+eof});
  try {
   await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
    const heldFetch=fetch;window.heldReads={logs:[],streams:[],runs:0};
    window.fetch=async(path,options)=>{
     const url=new URL(path,location.href),state=heldReads;
     if(url.pathname.endsWith('/logs')||url.pathname.endsWith('/containerlog')){if(url.searchParams.get('raw')!=='true')throw new Error('UI requested a discarded live preview');if(url.pathname.endsWith('/logs'))state.logs.push(performance.now());}
     if(url.pathname.endsWith('/containerlog/stream')){
      state.streams.push(performance.now());
      if(state.streams.length>40)throw new Error('held log request storm');
      ${eof?`return new Response(state.appended?'stats.go: invalid format\\noberth-hold: command exited 1; held for a fix; an agent can release the hold\\nrepair output\\n':'stats.go: invalid format\\noberth-hold: command exited 1; held for a fix; an agent can release the hold\\n');`:''}
     }
     if(url.pathname==='/api/runs/${'d'.repeat(32)}')state.runs++;
     return heldFetch(path,options);
    };`});
   await client.loaded('/runs/'+'d'.repeat(32),'.terminal pre');
   const wait=condition=>deadline('held log output',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(${condition})resolve();else setTimeout(test,10);};test();})`));
   await wait(`document.querySelector('.terminal pre').textContent.includes('stats.go: invalid format')&&document.querySelector('.terminal pre').textContent.includes('oberth-hold')`);
   check(await client.evaluate(`document.querySelector('.steps [aria-current="step"][data-key="[1].vet"] .step-icon')?.getAttribute('aria-label')==='held'&&document.querySelector('.log-line h2')?.textContent==='vet'`),'selected failed step did not read held');
   const wording=await client.evaluate(`(()=>{const page=main.cloneNode(true);page.querySelectorAll('.terminal').forEach(node=>node.remove());return {reason:screen.logHeader.querySelector('.step-reason')?.textContent,text:page.textContent};})()`);
   check(wording.reason?.includes('now')&&wording.text.includes('held for a fix')&&!/debugging/i.test(wording.text)&&!vocabularyFailures({'held run':wording.text}).length,'held state uses more than one name '+JSON.stringify(wording));
   const before=await client.evaluate(`(()=>{
    const output=document.querySelector('.terminal pre'),range=document.createRange();
    window.heldNode=output.firstChild;range.setStart(heldNode,0);range.setEnd(heldNode,8);
    getSelection().removeAllRanges();getSelection().addRange(range);
    heldReads.mutations=0;heldReads.removals=0;heldReads.empty=0;
    const replace=output.replaceChildren;
    output.replaceChildren=function(...nodes){if(!nodes.length)heldReads.empty++;return replace.apply(this,nodes);};
    new MutationObserver(records=>{heldReads.mutations+=records.length;heldReads.removals+=records.reduce((n,r)=>n+r.removedNodes.length,0);}).observe(output,{childList:true,characterData:true,subtree:true});
    return {runs:heldReads.runs,at:performance.now(),text:output.textContent};
   })()`);
   await pause(10200);
   await wait(`heldReads.runs>=${before.runs+10}`);
   const inspect=()=>client.evaluate(`({...heldReads,at:performance.now(),text:document.querySelector('.terminal pre').textContent,selection:getSelection().toString(),sameNode:heldNode===document.querySelector('.terminal pre').firstChild})`);
   const held=await inspect();
   // Ended reads repeat at most once per 900 ms (the spacing checked below), so their budget
   // follows how long the page has been open, not a fixed count: a loaded node stretches the
   // ten refresh ticks (11.6 s, 13 paced reads, one CI run) and must not fail paced polling.
   const paced=Math.floor(held.at/900)+1;
   check(held.logs.length<=(eof?paced:2)&&held.streams.length<=(eof?paced:1),'held log exceeded request budget '+JSON.stringify({eof,paced,held}));
   check(held.text===before.text&&held.empty===0&&held.removals===0&&held.mutations===0&&held.sameNode&&held.selection==='stats.go','held log changed across ten refresh ticks '+JSON.stringify({eof,held}));
   if(eof)check(held.streams.length>=8&&held.streams.slice(1).every((at,i)=>at-held.streams[i]>=900),'ended stream retries were not paced '+JSON.stringify(held.streams));
   await client.evaluate(`heldReads.appended=true;fetch('/example/held-log/append',{method:'POST'}).then(r=>{if(!r.ok)throw Error('append refused');})`);
   await wait(`document.querySelector('.terminal pre').textContent.endsWith('repair output\\n')`);
   const appended=await inspect();
   check(appended.text===before.text+'repair output\n'&&appended.sameNode&&appended.selection==='stats.go'&&appended.removals===0&&appended.empty===0&&appended.mutations>0,'new held output replaced existing text '+JSON.stringify({eof,appended}));
   const snapshots=await snapshotAppend(client);
   client.checkFatal();results.push({eof,before,held,appended,snapshots});
  } finally {await client.close();}
 }
 return results;
}

async function snapshotAppend(client) {
 const result=await deadline('retained log snapshots',()=>client.evaluate(`(async()=>{
  const original=fetch,view={logs:new AbortController()},regions={output:h('pre'),status:h('div'),controls:h('div')};
  const pane=h('section',{},regions.status,regions.output);main.append(pane);
  let content='retained first line\\n';
  window.fetch=(path,options)=>path.startsWith('/example/snapshot/')?Promise.resolve(new Response(JSON.stringify({content,meta:{}}))):original(path,options);
  try {
   await loadLog(view,'/example/snapshot',{},regions,false);
   const node=regions.output.firstChild,range=document.createRange();range.setStart(node,0);range.setEnd(node,8);getSelection().removeAllRanges();getSelection().addRange(range);
   const mutations=[];const observer=new MutationObserver(records=>mutations.push(...records));observer.observe(pane,{childList:true,characterData:true,subtree:true});
   for(let tick=0;tick<10;tick++)await loadLog(view,'/example/snapshot',{},regions,false);
   const unchanged=mutations.length;
   content+='retained next line\\n';await loadLog(view,'/example/snapshot',{},regions,false);
   const removed=mutations.reduce((n,r)=>n+r.removedNodes.length,0);
   observer.disconnect();return {unchanged,removed,sameNode:node===regions.output.firstChild,selection:getSelection().toString(),text:regions.output.textContent};
  }finally{view.logs.abort();window.fetch=original;pane.remove();}
 })()`));
 check(result.unchanged===0&&result.removed===0&&result.sameNode&&result.selection==='retained'&&result.text==='retained first line\nretained next line\n','retained snapshot was re-rendered '+JSON.stringify(result));
 return result;
}
