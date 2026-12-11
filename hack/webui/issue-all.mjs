import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueAll(client) {
 step('All landing and open milestone navigation');
 const fixture=workspaceFixture(),base=fixture.issues[0],failures=[],results=[];
 const tally=rows=>rows.reduce((c,i)=>{if(i.state==='closed')c.closed++;else{c.open++;c[i.work_status]++;if(i.lock)c.working++;}return c;},{working:0,open:0,closed:0,active:0,review:0,waiting:0,todo:0});
 const statuses=[...Array(4).fill('active'),...Array(2).fill('review'),...Array(2).fill('waiting'),...Array(16).fill('todo')];
 fixture.issues=Array.from({length:27},(_,k)=>({...base,id:1000-k,title:'G1 task '+k,milestone:7,state:[2,7,26].includes(k)?'closed':'open',work_status:[2,7,26].includes(k)?'todo':statuses.shift(),delivery:'none',stale:false}));
 fixture.issues.push(...['open','closed','open'].map((state,k)=>({...base,id:900-k,title:'Other task '+k,milestone:8,state,work_status:'todo',delivery:'none',stale:false})));
 fixture.issues.forEach(i=>{if(i.state!=='open'||i.work_status!=='active')i.lock=null;});
 fixture.milestones=[7,8].map(id=>({id,title:id===7?'G1':'G2',state:'open',kind:'milestone',counts:tally(fixture.issues.filter(i=>i.milestone===id))}));
 fixture.counts=tally(fixture.issues);fixture.unassigned={};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`const allFetch=fetch;window.allReads=[];window.fetch=(path,options)=>{const u=new URL(path,location.href);if(u.pathname==='/api/issues')allReads.push(Object.fromEntries(u.searchParams));return allFetch(path,options);};`});
 const pin=(ok,message,state)=>{if(!ok)failures.push(message+' '+JSON.stringify(state));};
 const snapshot=()=>client.evaluate(`({url:location.pathname+location.search,view:new URLSearchParams(location.search).get('view'),tabStart:document.querySelector('[aria-label="Issue views"]').getBoundingClientRect().x,milestone:new URLSearchParams(location.search).get('milestone'),tabs:[...document.querySelectorAll('[aria-label="Issue views"] .ltab')].map(n=>({key:[...n.classList].find(c=>c!=='ltab'&&c!=='none'),title:n.firstChild.textContent,count:n.querySelector('b').textContent,x:n.getBoundingClientRect().x})),sidebar:[...document.querySelectorAll('.ms-row')].map(n=>({name:n.querySelector('.ms-name').textContent,count:n.querySelector('.ms-count').textContent})),ids:[...document.querySelectorAll('.issues a.row[data-key]')].map(n=>Number(n.dataset.key)),closed:document.querySelectorAll('.issues a.row .work.closed').length,reads:allReads})`);
 const load=async path=>{await client.loaded(path,'.lens-tabs [aria-current="page"]');await client.evaluate('screen.reading');return snapshot();};
 const click=async expression=>{await client.evaluate(expression+';void 0');await client.evaluate('screen.reading');return snapshot();};
 const scoped=state=>{
  const q=new URL(state.url,client.origin).searchParams;
  pin(state.view==='all'&&state.milestone==='7'&&!['before','after','state','work_status','stale'].some(k=>q.has(k)),'milestone navigation must select All and reset status/cursors',state);
  pin(state.ids.length===24&&state.closed===0,'milestone All must contain all 24 open issues',state);
  const counts=Object.fromEntries(state.tabs.map(t=>[t.key,t.count]));
  pin(counts.all==='24'&&counts.working==='4'&&counts.closed==='3'&&counts.blocked==='2'&&counts.review==='2','milestone tab counts must share the selected scope',state);
 };
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  let state=await load('/issues');
  pin(state.view==='all'&&state.ids.length===26&&state.closed===0,'default landing must show all open issues',state);
  pin(state.tabs[0].key==='all'&&state.tabs[0].title==='Open'&&state.tabs[1].key==='working'&&state.tabs[0].x<state.tabs[1].x&&Math.abs(state.tabs[0].x-state.tabStart)<1,'All must be the first leftmost tab',state);
  pin(state.sidebar.find(r=>r.name==='G1').count==='24','global All sidebar must count the open milestone',state);
  state=await load('/issues?work_status=waiting&state=closed&stale=true');
  pin(state.view==='all'&&state.ids.length===26&&state.closed===0,'deleted issue URL filters must be ignored',state);
  await load('/issues?view=working&before=999');
  state=await click(`[...document.querySelectorAll('.ms-row')].find(n=>n.querySelector('.ms-name').textContent==='G1').click()`);scoped(state);results.push(state);
  pin(state.sidebar.find(r=>r.name==='G1').count==='24','sidebar All count must include only open issues',state);
  const share=state.url;state=await load(share);scoped(state);
  pin(state.reads.filter(r=>r.workspace==='true').length===1,'shareable milestone URL must read one workspace',state);
  await client.evaluate('window.allStart=allReads.length;refresh(screen);void 0');await client.evaluate('screen.reading');state=await snapshot();scoped(state);
  pin(state.reads.slice(await client.evaluate('allStart')).filter(r=>r.workspace==='true').length===1,'plain refresh must read exactly one workspace',state);
  for(const [view,count] of [['working',4],['closed',3],['all',24]]) {
   state=await click(`document.querySelector('.ltab.${view}').click()`);
   pin(state.view===view&&state.milestone==='7'&&state.ids.length===count,'explicit milestone tabs must keep scope and exact rows',state);
  }
  await load('/issues?view=working&milestone=7');
  state=await click(`[...document.querySelectorAll('.ms-row')].find(n=>n.getAttribute('aria-current')==='true').click()`);pin(state.milestone===null&&state.view==='working','selected milestone toggles off and keeps view',state);
  for(const target of [`.issue-group .group-name`,`.issue-group`]) {
   await load('/issues?view=working');
   state=await click(`document.querySelector(${JSON.stringify(target)}).click()`);scoped(state);
  }
  pin(await client.evaluate(`document.querySelector('.group-name').tagName==='A'&&new URL(document.querySelector('.group-name').href).searchParams.get('view')==='all'`),'milestone group title must be a shareable keyboard link',state);
  await load('/issues?view=working');
  await client.evaluate(`document.querySelector('.group-name').focus()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter'});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter'});await client.evaluate('screen.reading');scoped(await snapshot());
  await load('/issues?milestone=7&view=all');
  state=await click(`document.querySelector('.milestones .repo-reset').click()`);
  pin(!state.milestone&&state.view==='all'&&state.ids.length===26&&state.closed===0,'clear milestone must return to global open All',state);
  await load('/issues?view=working');
  state=await click(`const picker=document.querySelector('.milestone-picker');picker.value=[...picker.options].find(o=>o.textContent.startsWith('G1 ')).value;picker.dispatchEvent(new Event('change',{bubbles:true}))`);scoped(state);
  await load('/issues?view=working');
  await client.evaluate(`const jump=document.querySelector('#header-jump input');jump.focus();jump.value='G1';jump.dispatchEvent(new Event('input',{bubbles:true}));`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter'});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter'});await client.evaluate('screen.reading');scoped(await snapshot());
  for(const width of [1440,1100,400])for(const palette of ['light','dark','mono','color']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const geometry=await client.evaluate(`({overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().height),allVisible:document.querySelector('.ltab.all').checkVisibility(),allX:document.querySelector('.ltab.all').getBoundingClientRect().x,movingX:document.querySelector('.ltab.working').getBoundingClientRect().x,movingVisible:document.querySelector('.ltab.working').checkVisibility(),more:document.querySelector('.tab-more').checkVisibility()&&[...document.querySelector('.tab-more').options].some(o=>new URL(o.value||'/',location.href).searchParams.get('view')==='working'&&!o.disabled)})`);
   pin(!geometry.overflow&&geometry.rows.every(h=>h===37)&&geometry.allVisible&&(geometry.movingVisible?geometry.allX<geometry.movingX:geometry.more),'All and milestone rows must remain discoverable and one line',{width,palette,...geometry});results.push({width,palette,...geometry});
   if(palette==='light'){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/issue-all-${width}.png`,Buffer.from(shot.data,'base64'));}
  }
  await writeFile(client.artifacts+'/issue-all.json',JSON.stringify({results,failures},null,2)+'\n');
  check(!failures.length,failures.join('\n'));
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}
