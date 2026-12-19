import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection,fixtureIssueView} from './workspace-fixture.mjs';

export function milestoneFilterFixture() {
 const fixture=workspaceFixture(),base=fixture.issues[0];
 fixture.milestones=Array.from({length:50},(_,i)=>({id:1000+i,title:'Example plan '+String(i+1).padStart(2,'0'),state:i>0&&i%6===0?'closed':'open',kind:'milestone',milestone:i===1?1000:null}));
 fixture.issues=Array.from({length:48},(_,i)=>({...base,id:9000-i,title:'Example task '+i,milestone:1000+i,priority:['high','medium','low'][i%3],state:fixture.milestones[i].state==='closed'||i%7===0?'closed':'open',work_status:i%4===0?'review':'',lock:null,last_worker:null,delivery:'none',labels:[]}));
 return fixture;
}

export async function milestoneFilters(client) {
 const fixture=milestoneFilterFixture(),results=[];
 check(fixture.milestones.filter(m=>m.state==='closed').every(m=>fixture.issues.filter(i=>i.milestone===m.id).every(i=>i.state==='closed')),'archived fixture has no open issues');
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`window.milestoneReads=[];const milestoneFetch=fetch;window.fetch=(path,options)=>{const u=new URL(path,location.href);if(u.pathname==='/api/issues')milestoneReads.push(Object.fromEntries(u.searchParams));return milestoneFetch(path,options);};`});
 try {
  for(const width of [1280,390])for(const palette of ['light','dark'])for(const priority of ['high,medium','high','low'])for(const view of ['all','review','closed']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const path='/issues?view='+view+'&priority='+priority+'&upstreams=*';
   await client.loaded(path,'.milestone-title');await client.evaluate('screen.reading');
   await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready`);
   const selected=fixture.issues.filter(i=>priority.split(',').includes(i.priority));
   const matches=selected.filter(i=>view==='all'?i.state==='open':fixtureIssueView(i)===view);
   const belongs=(i,id)=>i.milestone===id||fixture.milestones.find(m=>m.id===i.milestone)?.milestone===id;
   const count=id=>matches.filter(i=>belongs(i,id)).length;
   const open=id=>selected.filter(i=>i.state==='open'&&belongs(i,id)).length;
   const fraction=id=>{
    const issues=selected.filter(i=>belongs(i,id));
    return issues.filter(i=>i.state==='closed').length+'/'+issues.length;
   };
   const expected=fixture.milestones.filter(m=>m.state==='open'&&count(m.id)>0).sort((a,b)=>open(b.id)-open(a.id)||b.id-a.id).slice(0,20).map(m=>String(m.id)).sort();
   const value=await client.evaluate(`(()=>{
    const side=document.querySelector('.issues-workspace > .milestones'),title=side.querySelector('.milestone-title'),box=title.getBoundingClientRect();
    const controls=[...side.querySelectorAll('.priority-toggle')];
    return {overflow:document.documentElement.scrollWidth>innerWidth,oldBox:!!side.querySelector('.priority-row,.priority-title'),columnHeader:!!side.querySelector('.head'),searches:document.querySelectorAll('.list-filter input').length+side.querySelectorAll('input').length,titleInputs:title.querySelectorAll('input[type=search]').length,titleSelects:title.querySelectorAll('select').length,titleParts:title.children.length,
     pickerOptions:[...document.querySelector('.milestone-picker').options].slice(1).map(n=>n.textContent),
     rows:[...side.querySelectorAll('.ms-row')].map(n=>({id:n.dataset.key,height:n.getBoundingClientRect().height,fraction:n.querySelector('.ms-fraction').textContent,segments:[...n.querySelectorAll('.done-bar i')].map(p=>p.className),width:n.scrollWidth,client:n.clientWidth})),
     controls:controls.map(n=>({text:n.querySelector('.priority-name').textContent,count:n.querySelector('b').textContent,on:n.getAttribute('aria-pressed'),visible:n.checkVisibility(),left:n.getBoundingClientRect().left,right:n.getBoundingClientRect().right})),title:{left:box.left,right:box.right,height:box.height,search:title.querySelector('input').getBoundingClientRect().width},picker:document.querySelector('.priority-picker').checkVisibility(),ids:[...document.querySelectorAll('.issues a.row')].map(n=>Number(n.dataset.key))};
   })()`);
   check(!value.overflow&&!value.oldBox&&!value.columnHeader&&value.searches===2&&value.titleInputs===1&&value.titleSelects===0&&value.titleParts===2,'milestone title owns only the inline priority toggles '+JSON.stringify({width,palette,priority,view,value}));
   check(JSON.stringify(value.rows.map(r=>r.id).sort())===JSON.stringify(expected),'milestones must follow list filters '+JSON.stringify({width,priority,view,expected,rows:value.rows}));
   check(value.rows.every(r=>r.height===37&&r.width<=r.client&&r.fraction===fraction(Number(r.id))),'whole milestone fraction or one-line row '+JSON.stringify({priority,view,rows:value.rows}));
   check(JSON.stringify(value.pickerOptions)===JSON.stringify(value.rows.map(({id})=>fixture.milestones.find(m=>m.id===Number(id)).title+' '+count(Number(id)))),'picker counts follow the active view');
   const candidates=fixture.issues.filter(i=>view==='all'?i.state==='open':fixtureIssueView(i)===view);
   const totals=Object.fromEntries(['high','medium','low'].map(p=>[p,candidates.filter(i=>i.priority===p).length]));
   check(value.controls.every((c,i)=>c.on===String(priority.split(',').includes(['high','medium','low'][i]))&&Number(c.count)===(totals[['high','medium','low'][i]]||0)),'priority toggles count candidate lists '+JSON.stringify(value.controls));
   check(width===1280?value.controls.every(c=>c.visible&&c.left>=value.title.left&&c.right<=value.title.right):value.picker&&value.controls.every(c=>!c.visible),'desktop toggles and phone picker remain reachable');
   check(width!==1280||value.title.search>=100,'milestone search needs at least 100px at 1280: '+JSON.stringify(value.title));
   check(value.ids.length===matches.length&&value.ids.every(id=>matches.some(i=>i.id===id)),'milestone and issue list answer different filters');
   if(priority==='high,medium'&&view==='all') {const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/matching-counts-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   results.push({width,palette,priority,view,...value});
  }
  for(const width of [1280,390])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all&priority=high,medium&upstreams=*','.milestone-title');await client.evaluate('screen.reading');
   await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready`);
   const before=await client.evaluate(`({reads:milestoneReads.length,ids:[...document.querySelectorAll('.issues a.row')].map(n=>n.dataset.key)})`);
   await client.evaluate(`document.querySelector('.milestone-archive').click();screen.reading`);
   const archived=await client.evaluate(`({state:new URLSearchParams(location.search).get('milestone_state'),link:document.querySelector('.milestone-archive').textContent,rows:[...document.querySelectorAll('.milestones .ms-row')].map(n=>Number(n.dataset.key)),links:[...document.querySelectorAll('.milestones .ms-row')].map(n=>({href:n.getAttribute('href'),quiet:n.classList.contains('quiet'),fraction:n.querySelector('.ms-fraction').textContent})),reads:milestoneReads.length,ids:[...document.querySelectorAll('.issues a.row')].map(n=>n.dataset.key)})`);
   check(archived.state==='closed'&&archived.link==='Open'&&archived.rows.length===fixture.milestones.filter(m=>m.state==='closed').length&&archived.rows.every(id=>fixture.milestones.find(m=>m.id===id).state==='closed')&&archived.reads>before.reads&&JSON.stringify(archived.ids)===JSON.stringify(before.ids),'Archived reads panel state on the server and preserves issues '+JSON.stringify(archived));
   check(archived.links.every(row=>new URL(row.href,'http://example.test').searchParams.get('view')==='closed'&&row.quiet===(row.fraction==='0/0')&&/^(\d+)\/\1$/.test(row.fraction)),'Archived rows use Closed counts and links '+JSON.stringify(archived));
   check(archived.links.some(row=>row.fraction==='0/0'),'Archived retains a milestone with no matching closed issues');
   {const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/archived-counts-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   await client.evaluate(`(()=>{const input=document.querySelector('.milestone-search');input.focus();input.value='plan 07';input.setSelectionRange(3,3);input.dispatchEvent(new Event('input',{bubbles:true}));})()`);
   await deadline('milestone server search',()=>client.evaluate(`new Promise(resolve=>{const frame=()=>{if(!screen.reading&&screen.listData?.choice.milestone_query==='plan 07')resolve();else requestAnimationFrame(frame);};frame();})`));
   const searched=await client.evaluate(`({name:new URLSearchParams(location.search).get('milestone_query'),rows:[...document.querySelectorAll('.milestones .ms-row')].map(n=>Number(n.dataset.key)),focus:document.activeElement===document.querySelector('.milestone-search'),caret:document.querySelector('.milestone-search').selectionStart,reads:milestoneReads.length})`);
   check(searched.name==='plan 07'&&JSON.stringify(searched.rows)==='[1006]'&&searched.focus&&searched.caret===3&&searched.reads>archived.reads,'milestone name search reaches the server and preserves caret '+JSON.stringify(searched));
   await client.evaluate(`document.querySelector('.milestone-archive').click();screen.reading`);
   check(await client.evaluate(`!new URLSearchParams(location.search).has('milestone_state')&&document.querySelector('.milestone-archive').textContent==='Archived'&&document.querySelector('.milestone-empty')?.textContent==='No milestones match these filters'`),'Archived link leads back to open milestones');
   await client.evaluate(`new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.back()})`);await client.evaluate('screen.reading');
   check(await client.evaluate(`new URLSearchParams(location.search).get('milestone_state')==='closed'&&document.querySelector('.milestone-archive').textContent==='Open'`),'browser history restores archive choice');
   results.push({width,before,archived,searched});
  }
  for(const width of [1280,390]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?milestone=1002&priority=high,medium','.milestone-title');await client.evaluate('screen.reading');
   check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='all'&&document.querySelector('.milestone-summary').dataset.key==='1002'&&!document.querySelector('.ms-row[aria-current=true]')`),'zero filtered open issues do not change the default milestone tab');
   check(await client.evaluate(`document.querySelector('.milestone-picker').selectedOptions[0].textContent==='Example plan 03 0'&&document.querySelector('.milestone-summary-facts').textContent.includes('1 open')`),'off-page picker uses filtered counts while the summary keeps complete progress');
   await client.loaded('/issues?view=review&kind=manual&milestone=1006&milestone_state=closed&before=9999','.milestone-title');await client.evaluate('screen.reading');
   const href=await client.evaluate(`document.querySelector('.ms-row[aria-current=true]').getAttribute('href')`),query=new URL(href,'http://example.test').searchParams;
   check(query.get('view')==='review'&&query.get('kind')==='manual'&&!query.has('milestone')&&!query.has('before'),'clear archived selection href keeps tab and kind');
   if(width===390)await client.evaluate(`(()=>{const picker=document.querySelector('.milestone-picker');picker.value=[...picker.options].find(n=>n.textContent==='All milestones').value;picker.dispatchEvent(new Event('change',{bubbles:true}));})()`);
   else await client.evaluate(`document.querySelector('.ms-row[aria-current=true]').dispatchEvent(new KeyboardEvent('keydown',{key:' ',bubbles:true,cancelable:true}))`);
   await client.evaluate('screen.reading');
   check(await client.evaluate(`(()=>{const q=new URLSearchParams(location.search);return q.get('view')==='review'&&q.get('kind')==='manual'&&!q.has('milestone')})()`),'clear archived selection keeps tab and kind');
  }
  for(const width of [1280,390])for(const path of ['/issues?view=all&priority=high&milestone=1049','/issues?view=working&priority=low']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded(path,'.milestone-title');await client.evaluate('screen.reading');
   const value=await client.evaluate(`({selected:[...document.querySelectorAll('.milestones .ms-row[aria-current=true]')].map(n=>({id:n.dataset.key,fraction:n.querySelector('.ms-fraction').textContent})),empty:document.querySelector('.milestone-empty')?.textContent,summary:document.querySelector('.milestone-summary')?.textContent,clear:!!document.querySelector('.milestone-clear')})`);
   check(path.includes('1049')?value.summary?.includes('0 open')&&value.summary.includes('0 closed')&&value.clear:value.empty==='No milestones match these filters','selected zero or whole empty line missing '+JSON.stringify(value));
   const titleFits=await client.evaluate(`(()=>{const n=document.querySelector('.milestone-title'),b=n.getBoundingClientRect();return [...n.children].filter(c=>c.checkVisibility()).every(c=>{const r=c.getBoundingClientRect();return r.left>=b.left&&r.right<=b.right&&r.bottom<=b.bottom});})()`);
   check(titleFits,'selected milestone title controls overlap or escape');
   results.push({path,width,...value});
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
 return results;
}
