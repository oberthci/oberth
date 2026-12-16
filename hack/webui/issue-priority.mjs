import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {priorityFocus} from './priority-focus.mjs';

export async function issuePriority(client) {
 step('Issue priority defaults, filtering, counts and compact rows');
 const fixture=workspaceFixture(),base=fixture.issues[0];
 fixture.issues=['high','medium','low'].map((priority,i)=>({...base,id:301-i,priority,title:'Example '+priority+' priority task',milestone:null,lock:null,labels:[],delivery:'none',work_status:'',state:'open'}));
 fixture.milestones=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 const load=path=>client.loaded(path,'.issues a.row');
 const snapshot=()=>client.evaluate(`({priorities:[...document.querySelectorAll('.issues a.row .issue-priority')].map(n=>({priority:n.classList[1],title:n.title,aria:n.getAttribute('aria-label')})),counts:[...document.querySelectorAll('.priority-row .ms-count')].map(n=>n.textContent).join(','),priorityLine:!!document.querySelector('.priority-counts'),selected:[...document.querySelectorAll('.priority-row')].filter(n=>n.getAttribute('aria-pressed')==='true').map(n=>n.querySelector('.ms-name').textContent),overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row')].map(n=>({height:n.getBoundingClientRect().height,mark:n.querySelector('.issue-priority').getBoundingClientRect().height,markWidth:n.querySelector('.issue-priority').getBoundingClientRect().width,visible:n.querySelector('.issue-priority').checkVisibility()})),theme:document.documentElement.dataset.theme,reads:uiFetches.filter(r=>r.path==='/api/issues').length})`);
 try {
  for(const width of [320,768,1280])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:palette}]});
   await load('/issues?upstreams=*');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const state=await snapshot();check(state.theme===palette,'priority palette '+JSON.stringify(state));
   check(JSON.stringify(state.priorities.map(n=>n.priority))==='["high","medium"]','default priority rows '+JSON.stringify(state));
   check(state.priorities.every(n=>n.title==='Priority: '+n.priority&&n.aria===n.title),'priority accessible name lost');
   check(!state.overflow&&state.rows.every(n=>n.height===37&&n.mark>0&&n.mark<=6&&n.markWidth===3&&n.visible),'priority rows wrapped '+JSON.stringify({width,palette,state}));
   check(!state.priorityLine&&state.counts==='1,1,1','priority filter counts '+state.counts);
   check(JSON.stringify(state.selected)==='["High","Medium"]','default selected priorities');
   const control=await client.evaluate(`innerWidth>=1100?document.querySelector('.priority-row').checkVisibility():document.querySelector('.priority-picker').checkVisibility()`);
   check(control,'priority filter unavailable at '+width);
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/issues-priority-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   results.push({width,palette,...state});
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
  await load('/issues?priority=low&upstreams=*');
  const low=await snapshot();check(low.priorities.length===1&&low.priorities[0].priority==='low'&&!low.priorityLine&&low.counts==='1,1,1','low filter '+JSON.stringify(low));
  await client.evaluate(`document.querySelector('.priority-row').parentElement.querySelector('.repo-reset').click()`);
  await client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelectorAll('.issues a.row').length===2&&!new URLSearchParams(location.search).has('priority')){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(document,{subtree:true,childList:true});test();})`);
  const reset=await snapshot();check(JSON.stringify(reset.selected)==='["High","Medium"]','Reset did not restore default');
  await load('/issues?priority=high,medium,low&upstreams=*');
  const all=await snapshot();check(all.priorities.length===3&&!all.priorityLine&&all.counts==='1,1,1','all priority filter '+JSON.stringify(all));
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/issues-priority-all-1280-dark.png',Buffer.from(shot.data,'base64'));
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 await writeFile(client.artifacts+'/priority-focus.json',JSON.stringify(await priorityFocus(client),null,2)+'\n');
 return results;
}
